package outbox

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domainoutbox "github.com/Tidehyc/gorangefeed/internal/domain/outbox"
)

type auditCancelPublisher struct {
	cancel context.CancelFunc
	calls  atomic.Int32
}

func (p *auditCancelPublisher) Publish(_ context.Context, _ *domainoutbox.Event) error {
	if p.calls.Add(1) == 1 && p.cancel != nil {
		p.cancel()
	}
	return nil
}

// TestAudit_OutboxScheduler_ConcurrentStartStopNoRace exercises rapid concurrent Start/Stop calls
// to catch WaitGroup.Add / Wait races.
func TestAudit_OutboxScheduler_ConcurrentStartStopNoRace(t *testing.T) {
	for i := 0; i < 100; i++ {
		repo := &mockOutboxRepo{}
		pub := &auditCancelPublisher{}
		sched, err := NewScheduler(repo, pub,
			WithPollInterval(5*time.Millisecond),
			WithReclaimInterval(5*time.Millisecond),
		)
		if err != nil {
			t.Fatalf("NewScheduler: %v", err)
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = sched.Start(context.Background())
		}()
		go func() {
			defer wg.Done()
			sched.Stop()
		}()
		wg.Wait()
		sched.Stop()
	}
}

// TestAudit_OutboxScheduler_PollAndDispatchStopsOnCancel ensures PollAndDispatch stops iterating
// claimed events once ctx is canceled instead of publishing the entire remaining batch.
func TestAudit_OutboxScheduler_PollAndDispatchStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repo := &mockOutboxRepo{}
	for i := 0; i < 5; i++ {
		ev, err := domainoutbox.NewEvent("test.event", map[string]any{"i": i})
		if err != nil {
			t.Fatalf("NewEvent: %v", err)
		}
		repo.events = append(repo.events, ev)
	}
	pub := &auditCancelPublisher{cancel: cancel}
	sched, err := NewScheduler(repo, pub, WithBatchSize(5))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}

	if _, err := sched.PollAndDispatch(ctx); err != nil {
		t.Fatalf("PollAndDispatch: %v", err)
	}
	if got := pub.calls.Load(); got != 1 {
		t.Fatalf("Publish called %d times after ctx canceled on 1st event, want 1", got)
	}
}
