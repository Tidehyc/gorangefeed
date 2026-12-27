package feed

import (
	"context"
	"fmt"
	"testing"
	"time"

	domainfeed "github.com/Tidehyc/gorangefeed/internal/domain/feed"
	"github.com/Tidehyc/gorangefeed/internal/infra/rabbitmq"
)

// TestAudit_HotScoreConsumer_ParsesInteractionTimestamps ensures liked_at/unliked_at/commented_at/deleted_at
// fields emitted by interaction service are honored instead of silently falling back to time.Now().
func TestAudit_HotScoreConsumer_ParsesInteractionTimestamps(t *testing.T) {
	cases := []struct {
		name       string
		routingKey string
		field      string
	}{
		{"liked_at", rabbitmq.RoutingKeyInteractionLiked, "liked_at"},
		{"unliked_at", rabbitmq.RoutingKeyInteractionUnliked, "unliked_at"},
		{"commented_at", rabbitmq.RoutingKeyInteractionCommented, "commented_at"},
		{"deleted_at", rabbitmq.RoutingKeyInteractionCommentDelete, "deleted_at"},
	}

	wantTime := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &mockHotStoreForConsumer{}
			dedup := &mockDeduplicatorForFanout{}
			c, err := NewHotScoreConsumer(store, dedup)
			if err != nil {
				t.Fatalf("NewHotScoreConsumer: %v", err)
			}
			payload := []byte(fmt.Sprintf(`{"video_id":1001,"%s":"%s"}`, tc.field, wantTime.Format(time.RFC3339)))
			if err := c.HandleEngagementEvent(context.Background(), fmt.Sprintf("ev-ts-%d", i), tc.routingKey, payload); err != nil {
				t.Fatalf("HandleEngagementEvent: %v", err)
			}
			if len(store.calls) != 1 {
				t.Fatalf("expected 1 score call, got %d", len(store.calls))
			}
			if !store.calls[0].occurredAt.Equal(wantTime) {
				t.Fatalf("occurredAt = %v, want %v", store.calls[0].occurredAt, wantTime)
			}
		})
	}
}

// TestAudit_HydrateFeedPage_NilCachedPageNoPanic verifies hydrateFeedPage does not dereference nil cachedPage.
func TestAudit_HydrateFeedPage_NilCachedPageNoPanic(t *testing.T) {
	s := &service{}
	page, err := s.hydrateFeedPage(context.Background(), nil, 0)
	if err != nil {
		t.Fatalf("hydrateFeedPage(nil) unexpected err: %v", err)
	}
	if page == nil || len(page.Items) != 0 {
		t.Fatalf("expected empty FeedPage, got %+v", page)
	}
}

type auditHotStoreStub struct{}

func (auditHotStoreStub) IncrScore(context.Context, int64, float64, time.Time) error { return nil }
func (auditHotStoreStub) ApplyEngagementOnce(context.Context, string, int64, float64, time.Time) (bool, error) {
	return true, nil
}
func (auditHotStoreStub) MergeWindow(context.Context, time.Time, int) (string, error) {
	return "w", nil
}
func (auditHotStoreStub) ListBySnapshot(context.Context, time.Time, int, int) ([]int64, error) {
	return []int64{1, 2, 3}, nil
}
func (auditHotStoreStub) GetSnapshotTotal(context.Context, time.Time) (int64, error) {
	return 3, nil
}

// TestAudit_HotCache_BoundedSize verifies that rotating distinct as_of/offset keys cannot grow
// s.hotCache without bound in memory.
func TestAudit_HotCache_BoundedSize(t *testing.T) {
	s := &service{
		hotStore: auditHotStoreStub{},
		hotCache: make(map[string]hotCacheEntry),
	}
	base := time.Now().Truncate(time.Minute)
	for i := 0; i < 650; i++ {
		asOf := base.Add(-time.Duration(i) * time.Minute)
		if _, _, err := s.hotPageIDs(context.Background(), asOf.Unix(), asOf, 0, 10); err != nil {
			t.Fatalf("hotPageIDs %d: %v", i, err)
		}
	}
	s.hotCacheMu.Lock()
	n := len(s.hotCache)
	s.hotCacheMu.Unlock()
	if n > 512 {
		t.Fatalf("hotCache grew unboundedly: len=%d, want <= 512", n)
	}
	_ = domainfeed.DefaultLimit
}
