package feed_test

import (
	"context"
	"sync"
	"testing"

	domainfeed "github.com/Tidehyc/gorangefeed/internal/domain/feed"
	servicefeed "github.com/Tidehyc/gorangefeed/internal/service/feed"
)

// TestService_GetHotFeed_ResultCacheCollapsesStoreCalls verifies the short-TTL in-process
// cache: repeated first-page requests inside the TTL window must not re-hit the hot store,
// and a burst of concurrent first-page requests must collapse into a single store load.
func TestService_GetHotFeed_ResultCacheCollapsesStoreCalls(t *testing.T) {
	ctx := context.Background()

	hotStore := &mockHotStoreForService{
		snapshotIDs: []int64{101, 102, 103, 104, 105, 106, 107, 108, 109, 110, 111, 112},
	}
	cardMap := make(map[int64]*domainfeed.FeedCard)
	statMap := make(map[int64]*domainfeed.FeedStat)
	for _, id := range hotStore.snapshotIDs {
		cardMap[id] = &domainfeed.FeedCard{VideoID: id, AuthorID: id*10 + 1, Title: "Hot Video"}
		statMap[id] = &domainfeed.FeedStat{VideoID: id, LikeCount: 100}
	}

	svc := servicefeed.NewService(
		&mockTimelineRepo{},
		&mockPageCache{},
		&mockCardCache{cards: cardMap},
		&mockStatCache{stats: statMap},
		&mockExposureRepo{},
		&mockDBRepo{cardsMap: cardMap, statsMap: statMap},
		servicefeed.WithHotTimelineStore(hotStore),
	)

	// Concurrent burst on the same first page: singleflight + cache => one store load.
	const burst = 32
	var wg sync.WaitGroup
	errs := make(chan error, burst)
	for i := 0; i < burst; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			page, err := svc.GetHotFeed(ctx, 10001, "", 10)
			if err == nil && len(page.Items) != 10 {
				err = errUnexpectedPageSize
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent GetHotFeed failed: %v", err)
		}
	}
	if hotStore.listCalls != 1 || hotStore.totalCalls != 1 {
		t.Fatalf("expected 1 store load for %d concurrent requests, got list=%d total=%d",
			burst, hotStore.listCalls, hotStore.totalCalls)
	}

	// Sequential repeat inside the TTL window: still served from cache.
	if _, err := svc.GetHotFeed(ctx, 10001, "", 10); err != nil {
		t.Fatalf("repeat GetHotFeed failed: %v", err)
	}
	if hotStore.listCalls != 1 || hotStore.totalCalls != 1 {
		t.Fatalf("expected cache hit on repeat request, got list=%d total=%d",
			hotStore.listCalls, hotStore.totalCalls)
	}

	// A different page size is a different cache key and loads once more.
	if _, err := svc.GetHotFeed(ctx, 10001, "", 5); err != nil {
		t.Fatalf("different-limit GetHotFeed failed: %v", err)
	}
	if hotStore.listCalls != 2 || hotStore.totalCalls != 2 {
		t.Fatalf("expected one more store load for different limit, got list=%d total=%d",
			hotStore.listCalls, hotStore.totalCalls)
	}
}

var errUnexpectedPageSize = &pageSizeError{}

type pageSizeError struct{}

func (*pageSizeError) Error() string { return "unexpected hot page size" }
