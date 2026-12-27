package redis

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"

	domainnotification "github.com/Tidehyc/gorangefeed/internal/domain/notification"
)

// TestAudit_MemoryBroadcaster_CloseExitsGoroutinesAndConcurrentRace verifies that Close() releases
// cleanup goroutines even when callers subscribed with context.Background(), and that concurrent
// Subscribe/Publish/Close calls have no data races.
func TestAudit_MemoryBroadcaster_CloseExitsGoroutinesAndConcurrentRace(t *testing.T) {
	before := runtime.NumGoroutine()

	mb := NewMemoryBroadcaster()
	for i := 0; i < 20; i++ {
		if _, err := mb.Subscribe(context.Background()); err != nil {
			t.Fatalf("Subscribe %d: %v", i, err)
		}
	}
	if err := mb.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	after := runtime.NumGoroutine()
	if after > before+2 {
		t.Fatalf("goroutine leak after MemoryBroadcaster.Close(): before=%d after=%d (leaked ~%d)", before, after, after-before)
	}

	// Concurrent Subscribe/Publish/Close stress check under -race.
	for iter := 0; iter < 50; iter++ {
		b := NewMemoryBroadcaster()
		var wg sync.WaitGroup
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = b.Subscribe(context.Background())
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = b.Publish(context.Background(), &domainnotification.Notification{ID: 1, RecipientID: 1})
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = b.Close()
		}()
		wg.Wait()
	}
}
