package feed_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domainfeed "github.com/Tidehyc/gorangefeed/internal/domain/feed"
	domainoutbox "github.com/Tidehyc/gorangefeed/internal/domain/outbox"
	domainrelation "github.com/Tidehyc/gorangefeed/internal/domain/relation"
	servicefeed "github.com/Tidehyc/gorangefeed/internal/service/feed"
)

type auditRelationRepo struct {
	mu            sync.Mutex
	followingIDs  []int64
	stats         map[int64]*domainrelation.RelationStats
	getStatsCalls atomic.Int32
	batchCalls    atomic.Int32
	getStatsErr   error
	batchStatsErr error
}

func (m *auditRelationRepo) Follow(context.Context, int64, int64, *domainoutbox.Event) (bool, error) {
	return true, nil
}
func (m *auditRelationRepo) Unfollow(context.Context, int64, int64, *domainoutbox.Event) (bool, error) {
	return true, nil
}
func (m *auditRelationRepo) GetRelation(context.Context, int64, int64) (*domainrelation.Friendship, error) {
	return nil, nil
}
func (m *auditRelationRepo) BatchIsFollowed(_ context.Context, _ int64, ids []int64) (map[int64]bool, error) {
	res := make(map[int64]bool, len(ids))
	for _, id := range ids {
		res[id] = true
	}
	return res, nil
}
func (m *auditRelationRepo) ListFollowingIDs(context.Context, int64, int64, int) ([]int64, int64, bool, error) {
	return m.followingIDs, 0, false, nil
}
func (m *auditRelationRepo) ListFollowerIDs(context.Context, int64, int64, int) ([]int64, int64, bool, error) {
	return nil, 0, false, nil
}
func (m *auditRelationRepo) GetStats(_ context.Context, userID int64) (*domainrelation.RelationStats, error) {
	m.getStatsCalls.Add(1)
	if m.getStatsErr != nil {
		return nil, m.getStatsErr
	}
	if s, ok := m.stats[userID]; ok {
		return s, nil
	}
	return &domainrelation.RelationStats{UserID: userID}, nil
}
func (m *auditRelationRepo) BatchGetStats(_ context.Context, userIDs []int64) (map[int64]*domainrelation.RelationStats, error) {
	m.batchCalls.Add(1)
	if m.batchStatsErr != nil {
		return nil, m.batchStatsErr
	}
	res := make(map[int64]*domainrelation.RelationStats, len(userIDs))
	for _, uid := range userIDs {
		if s, ok := m.stats[uid]; ok {
			res[uid] = s
		}
	}
	return res, nil
}

type auditFollowingStore struct {
	mu                sync.Mutex
	outbox            map[int64][]int64
	singleOutboxCalls atomic.Int32
	batchOutboxCalls  atomic.Int32
	prewarmCalls      atomic.Int32
	prewarmDone       chan struct{}
	inboxExists       bool
	checkInboxErr     error
	inboxIDsErr       error
	batchOutboxErr    error
	dbVideos          []int64
	dbErr             error
}

func (m *auditFollowingStore) PushToInboxes(context.Context, []int64, int64, int) error { return nil }
func (m *auditFollowingStore) PushToAuthorOutbox(context.Context, int64, int64, int) error {
	return nil
}
func (m *auditFollowingStore) GetInboxVideoIDs(context.Context, int64, int64, int) ([]int64, error) {
	if m.inboxIDsErr != nil {
		return nil, m.inboxIDsErr
	}
	return nil, nil
}
func (m *auditFollowingStore) GetAuthorOutboxVideoIDs(_ context.Context, authorID int64, _ int64, _ int) ([]int64, error) {
	m.singleOutboxCalls.Add(1)
	return m.outbox[authorID], nil
}
func (m *auditFollowingStore) BatchGetAuthorOutboxVideoIDs(_ context.Context, authorIDs []int64, _ int64, _ int) (map[int64][]int64, error) {
	m.batchOutboxCalls.Add(1)
	if m.batchOutboxErr != nil {
		return nil, m.batchOutboxErr
	}
	res := make(map[int64][]int64, len(authorIDs))
	for _, aid := range authorIDs {
		res[aid] = m.outbox[aid]
	}
	return res, nil
}
func (m *auditFollowingStore) CheckInboxExists(context.Context, int64) (bool, error) {
	if m.checkInboxErr != nil {
		return false, m.checkInboxErr
	}
	return m.inboxExists, nil
}
func (m *auditFollowingStore) PrewarmInbox(context.Context, int64, []int64, int) error {
	time.Sleep(25 * time.Millisecond)
	m.prewarmCalls.Add(1)
	if m.prewarmDone != nil {
		select {
		case m.prewarmDone <- struct{}{}:
		default:
		}
	}
	return nil
}
func (m *auditFollowingStore) ListFollowingVideosFromDB(context.Context, []int64, int64, int) ([]int64, error) {
	if m.dbErr != nil {
		return nil, m.dbErr
	}
	return m.dbVideos, nil
}

func newAuditFollowingFeedService(rel domainrelation.Repository, fol domainfeed.FollowingFeedRepository) servicefeed.Service {
	dbRepo := &mockDBRepo{
		cardsMap: map[int64]*domainfeed.FeedCard{
			101: {VideoID: 101, AuthorID: 1, Title: "v101"},
			102: {VideoID: 102, AuthorID: 2, Title: "v102"},
			103: {VideoID: 103, AuthorID: 3, Title: "v103"},
		},
		statsMap: map[int64]*domainfeed.FeedStat{
			101: {VideoID: 101},
			102: {VideoID: 102},
			103: {VideoID: 103},
		},
	}
	return servicefeed.NewService(
		&mockTimelineRepo{},
		&mockPageCache{},
		&mockCardCache{},
		&mockStatCache{},
		&mockExposureRepo{},
		dbRepo,
		servicefeed.WithFollowingDependencies(fol, rel, nil),
	)
}

// Storage errors in the candidate-gathering steps degrade instead of failing the
// whole page: stats failures treat every author as normal, outbox/inbox/DB failures
// skip that source, and an inbox-exists failure falls back to the DB query.
func TestAudit_ListFollowingFeed_DegradesOnStorageErrors(t *testing.T) {
	normalStats := map[int64]*domainrelation.RelationStats{1: {UserID: 1, FollowerCount: 10}}

	t.Run("stats error treats authors as normal and serves DB fallback", func(t *testing.T) {
		rel := &auditRelationRepo{
			followingIDs:  []int64{1, 2},
			getStatsErr:   errors.New("mysql stats down"),
			batchStatsErr: errors.New("mysql stats down"),
		}
		fol := &auditFollowingStore{dbVideos: []int64{101}}
		svc := newAuditFollowingFeedService(rel, fol)
		page, err := svc.ListFollowingFeed(context.Background(), 99, 0, 10)
		if err != nil {
			t.Fatalf("expected degraded page, got error: %v", err)
		}
		if len(page.Items) != 1 || page.Items[0].ID != 101 {
			t.Fatalf("expected DB fallback item 101, got %+v", page.Items)
		}
	})

	t.Run("big V outbox error skips big V candidates", func(t *testing.T) {
		rel := &auditRelationRepo{
			followingIDs: []int64{1},
			stats:        map[int64]*domainrelation.RelationStats{1: {UserID: 1, FollowerCount: 10000}},
		}
		fol := &auditFollowingStore{batchOutboxErr: errors.New("redis outbox down")}
		svc := newAuditFollowingFeedService(rel, fol)
		page, err := svc.ListFollowingFeed(context.Background(), 99, 0, 10)
		if err != nil {
			t.Fatalf("expected degraded page, got error: %v", err)
		}
		if len(page.Items) != 0 {
			t.Fatalf("expected empty page, got %+v", page.Items)
		}
	})

	t.Run("inbox exists error falls back to DB", func(t *testing.T) {
		rel := &auditRelationRepo{followingIDs: []int64{1}, stats: normalStats}
		fol := &auditFollowingStore{checkInboxErr: errors.New("redis down"), dbVideos: []int64{102}}
		svc := newAuditFollowingFeedService(rel, fol)
		page, err := svc.ListFollowingFeed(context.Background(), 99, 0, 10)
		if err != nil {
			t.Fatalf("expected degraded page, got error: %v", err)
		}
		if len(page.Items) != 1 || page.Items[0].ID != 102 {
			t.Fatalf("expected DB fallback item 102, got %+v", page.Items)
		}
	})

	t.Run("inbox read error skips inbox candidates", func(t *testing.T) {
		rel := &auditRelationRepo{followingIDs: []int64{1}, stats: normalStats}
		fol := &auditFollowingStore{inboxExists: true, inboxIDsErr: errors.New("redis inbox down")}
		svc := newAuditFollowingFeedService(rel, fol)
		page, err := svc.ListFollowingFeed(context.Background(), 99, 0, 10)
		if err != nil {
			t.Fatalf("expected degraded page, got error: %v", err)
		}
		if len(page.Items) != 0 {
			t.Fatalf("expected empty page, got %+v", page.Items)
		}
	})

	t.Run("DB fallback error returns empty page", func(t *testing.T) {
		rel := &auditRelationRepo{followingIDs: []int64{1}, stats: normalStats}
		fol := &auditFollowingStore{inboxExists: false, dbErr: errors.New("mysql fallback down")}
		svc := newAuditFollowingFeedService(rel, fol)
		page, err := svc.ListFollowingFeed(context.Background(), 99, 0, 10)
		if err != nil {
			t.Fatalf("expected degraded page, got error: %v", err)
		}
		if len(page.Items) != 0 {
			t.Fatalf("expected empty page, got %+v", page.Items)
		}
	})
}

func TestAudit_ListFollowingFeed_DeduplicatesConcurrentPrewarm(t *testing.T) {
	rel := &auditRelationRepo{
		followingIDs: []int64{1},
		stats:        map[int64]*domainrelation.RelationStats{1: {UserID: 1, FollowerCount: 10}},
	}
	fol := &auditFollowingStore{
		inboxExists: false,
		dbVideos:    []int64{101, 102},
		prewarmDone: make(chan struct{}, 1),
	}
	svc := newAuditFollowingFeedService(rel, fol)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = svc.ListFollowingFeed(context.Background(), 777, 0, 10)
		}()
	}
	wg.Wait()
	time.Sleep(100 * time.Millisecond)

	if got := fol.prewarmCalls.Load(); got != 1 {
		t.Fatalf("PrewarmInbox called %d times under 20 concurrent cold-start requests, want 1", got)
	}
}

func TestAudit_ListFollowingFeed_UsesBatchStatsAndBatchOutbox(t *testing.T) {
	rel := &auditRelationRepo{
		followingIDs: []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
		stats: map[int64]*domainrelation.RelationStats{
			1:  {UserID: 1, FollowerCount: 100},
			2:  {UserID: 2, FollowerCount: 100},
			3:  {UserID: 3, FollowerCount: 100},
			4:  {UserID: 4, FollowerCount: 100},
			5:  {UserID: 5, FollowerCount: 100},
			6:  {UserID: 6, FollowerCount: 10000},
			7:  {UserID: 7, FollowerCount: 10000},
			8:  {UserID: 8, FollowerCount: 10000},
			9:  {UserID: 9, FollowerCount: 10000},
			10: {UserID: 10, FollowerCount: 10000},
		},
	}
	fol := &auditFollowingStore{
		inboxExists: true,
		outbox: map[int64][]int64{
			6:  {101},
			7:  {102},
			10: {103},
		},
	}
	svc := newAuditFollowingFeedService(rel, fol)

	page, err := svc.ListFollowingFeed(context.Background(), 42, 0, 10)
	if err != nil {
		t.Fatalf("ListFollowingFeed: %v", err)
	}
	if got := rel.batchCalls.Load(); got != 1 {
		t.Errorf("BatchGetStats calls = %d, want 1", got)
	}
	if got := rel.getStatsCalls.Load(); got != 0 {
		t.Errorf("GetStats (N+1) calls = %d, want 0", got)
	}
	if got := fol.batchOutboxCalls.Load(); got != 1 {
		t.Errorf("BatchGetAuthorOutboxVideoIDs calls = %d, want 1", got)
	}
	if got := fol.singleOutboxCalls.Load(); got != 0 {
		t.Errorf("GetAuthorOutboxVideoIDs (N+1) calls = %d, want 0", got)
	}
	if len(page.Items) != 3 || page.Items[0].ID != 103 || page.Items[1].ID != 102 || page.Items[2].ID != 101 {
		t.Errorf("unexpected merged page items: %+v", page.Items)
	}
}
