package scheduler_test

import (
	"context"
	"sync"
	"testing"
	"time"

	infrascheduler "github.com/Tidehyc/gorangefeed/internal/infra/scheduler"
)

// TestAudit_DelayedScheduler_ConcurrentStartStopAndHookNoRace exercises concurrent Start, Stop,
// and SetOnPublishedHook calls to detect WaitGroup.Add/Wait and hook field data races.
func TestAudit_DelayedScheduler_ConcurrentStartStopAndHookNoRace(t *testing.T) {
	for i := 0; i < 100; i++ {
		s := infrascheduler.NewDelayedScheduler(nil, nil, nil, nil, nil, nil, nil, &infrascheduler.Config{
			PollInterval: time.Hour, // avoid touching nil rdb on tick
		})
		ctx, cancel := context.WithCancel(context.Background())
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			s.Start(ctx)
		}()
		go func() {
			defer wg.Done()
			s.Stop()
		}()
		go func() {
			defer wg.Done()
			s.SetOnPublishedHook(func(context.Context, int64, int64) {})
		}()
		wg.Wait()
		cancel()
		s.Stop()
	}
}
