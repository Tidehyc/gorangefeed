package notification_test

import (
	"context"
	"sync"
	"testing"
	"time"

	domainnotification "github.com/Tidehyc/gorangefeed/internal/domain/notification"
	infraredis "github.com/Tidehyc/gorangefeed/internal/infra/redis"
	servicenotification "github.com/Tidehyc/gorangefeed/internal/service/notification"
)

// TestAudit_SSEHub_ConcurrentBroadcastAndUnregisterNoPanic hammers concurrent Register/Unregister
// against active broadcast dispatch to catch send-on-closed-channel panics and data races.
func TestAudit_SSEHub_ConcurrentBroadcastAndUnregisterNoPanic(t *testing.T) {
	broadcaster := infraredis.NewMemoryBroadcaster()
	defer broadcaster.Close()

	hub, err := servicenotification.NewSSEHub(newMockRepo(), broadcaster, nil)
	if err != nil {
		t.Fatalf("NewSSEHub: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := hub.Start(ctx); err != nil {
		t.Fatalf("hub.Start: %v", err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup

	// Publishers flooding broadcasts for user 1.
	for p := 0; p < 4; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int64(1); ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				_ = broadcaster.Publish(ctx, &domainnotification.Notification{
					ID:          i,
					RecipientID: 1,
					Type:        domainnotification.TypeLike,
					CreatedAt:   time.Now().UTC(),
				})
			}
		}()
	}

	// Subscribers rapidly registering and unregistering (closing channels).
	for s := 0; s < 4; s++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				ch := hub.Register(1)
				hub.Unregister(1, ch)
			}
		}()
	}

	time.Sleep(250 * time.Millisecond)
	close(stop)
	wg.Wait()
	_ = hub.Close()
}
