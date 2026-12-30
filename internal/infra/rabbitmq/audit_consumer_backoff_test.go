package rabbitmq

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

type stubAcknowledger struct {
	mu          sync.Mutex
	nacks       []bool
	nackTimes   []time.Time
	acks        int
	onNackReque func()
}

func (s *stubAcknowledger) Ack(tag uint64, multiple bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acks++
	return nil
}

func (s *stubAcknowledger) Nack(tag uint64, multiple bool, requeue bool) error {
	s.mu.Lock()
	s.nacks = append(s.nacks, requeue)
	s.nackTimes = append(s.nackTimes, time.Now())
	s.mu.Unlock()
	if requeue && s.onNackReque != nil {
		s.onNackReque()
	}
	return nil
}

func (s *stubAcknowledger) Reject(tag uint64, requeue bool) error {
	return s.Nack(tag, false, requeue)
}

// TestAudit_ConsumerHandleFailure_AppliesBackoffBeforeRequeue verifies that transient handler
// failures back off before Nack(false, true) instead of immediately hot-looping the retry budget.
func TestAudit_ConsumerHandleFailure_AppliesBackoffBeforeRequeue(t *testing.T) {
	c := &Consumer{
		queue:       "queue.test.backoff",
		maxAttempts: 5,
		attempts:    newMemoryAttemptTracker(),
	}
	ack := &stubAcknowledger{}
	d := amqp.Delivery{
		Acknowledger: ack,
		MessageId:    "evt-backoff-1",
		Body:         []byte(`{"ok":true}`),
	}

	start := time.Now()
	c.handleFailure(context.Background(), nil, d, errors.New("transient error"))
	elapsed := time.Since(start)

	ack.mu.Lock()
	defer ack.mu.Unlock()
	if len(ack.nacks) != 1 || !ack.nacks[0] {
		t.Fatalf("expected 1 requeue Nack, got %v", ack.nacks)
	}
	// Default first retry backoff is 100ms; allow slight timer jitter.
	if elapsed < 80*time.Millisecond {
		t.Fatalf("handleFailure requeued immediately after %v without backoff (want >= 80ms)", elapsed)
	}
}

// TestAudit_ConsumerHandleFailure_BackoffRespectsContextCancel verifies that canceling ctx during
// retry backoff wakes promptly rather than waiting for the full backoff delay.
func TestAudit_ConsumerHandleFailure_BackoffRespectsContextCancel(t *testing.T) {
	c := &Consumer{
		queue:       "queue.test.cancel",
		maxAttempts: 5,
		attempts:    newMemoryAttemptTracker(),
	}
	ack := &stubAcknowledger{}
	d := amqp.Delivery{
		Acknowledger: ack,
		MessageId:    "evt-backoff-cancel",
		Body:         []byte(`{"ok":true}`),
	}

	// Prime 3 prior attempts so exponential backoff is significantly longer than 50ms.
	for i := 0; i < 3; i++ {
		_, _ = c.attempts.Increment(context.Background(), c.attemptKey(d))
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	c.handleFailure(ctx, nil, d, errors.New("transient error"))
	elapsed := time.Since(start)

	ack.mu.Lock()
	defer ack.mu.Unlock()
	if len(ack.nacks) != 1 || !ack.nacks[0] {
		t.Fatalf("expected 1 requeue Nack on canceled backoff, got %v", ack.nacks)
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("handleFailure did not stop promptly on ctx cancel: elapsed=%v", elapsed)
	}
}
