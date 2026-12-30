package feed

import (
	"context"
	"time"
)

// TimelineRepository manages the L2 Redis sorted-set global timeline.
type TimelineRepository interface {
	// GetFloor returns the lowest video ID currently retained in the timeline.
	GetFloor(ctx context.Context) (int64, error)
	// SetFloor sets the floor watermark explicitly.
	SetFloor(ctx context.Context, floor int64) error
	// Append adds a new video ID to the timeline using its ID as the score.
	Append(ctx context.Context, videoID int64) error
	// AppendWithSeq adds a new video ID to the timeline using explicit publish sequence as score.
	AppendWithSeq(ctx context.Context, videoID int64, seq int64) error
	// Remove removes a video ID from the timeline (e.g. on takedown or deletion).
	Remove(ctx context.Context, videoID int64) error
	// Trim removes all entries with scores strictly below floor and sets the floor key atomically.
	Trim(ctx context.Context, floor int64) error
	// ListByCursor queries the timeline strictly below cursor (or from top if cursor=0) with limit.
	ListByCursor(ctx context.Context, cursor int64, limit int) ([]int64, error)
	// Rebuild repopulates the timeline with a list of video IDs and resets the floor.
	Rebuild(ctx context.Context, videoIDs []int64, floor int64) error
}

// PageCacheRepository handles L1 logical-expiration page caching.
type PageCacheRepository interface {
	// GetPage retrieves a cached page from L1.
	GetPage(ctx context.Context, key string) (*CachedPage, bool, error)
	// SetPage stores a cached page into L1 with physical TTL.
	SetPage(ctx context.Context, key string, page *CachedPage, ttl time.Duration) error
	// DeletePage evicts a cached page from L1.
	DeletePage(ctx context.Context, key string) error
}

// CardCacheRepository manages L3 static video card caching.
type CardCacheRepository interface {
	// GetCards fetches video cards by IDs in batch. Returns only found cards.
	GetCards(ctx context.Context, videoIDs []int64) (map[int64]*FeedCard, error)
	// SetCards writes video cards to cache with TTL.
	SetCards(ctx context.Context, cards []*FeedCard, ttl time.Duration) error
}

// StatCacheRepository manages L4 volatile video engagement metrics caching.
type StatCacheRepository interface {
	// GetStats fetches video stats by IDs in batch. Returns only found stats.
	GetStats(ctx context.Context, videoIDs []int64) (map[int64]*FeedStat, error)
	// SetStats writes video stats to cache with TTL.
	SetStats(ctx context.Context, stats []*FeedStat, ttl time.Duration) error
	// InvalidateStat evicts or invalidates a video's stat cache.
	InvalidateStat(ctx context.Context, videoID int64) error
}

// LikeRankVideo represents a video ID and its accumulated like count for ranking.
type LikeRankVideo struct {
	VideoID   int64
	LikeCount int64
}

// FeedDBRepository queries MySQL for persistent fallback and cold data.
type FeedDBRepository interface {
	// ListColdVideos queries published videos older than cursor from MySQL.
	ListColdVideos(ctx context.Context, cursor int64, limit int) ([]*FeedCard, []*FeedStat, int64, bool, error)
	// GetCardsByIDs queries static video information along with author profiles.
	GetCardsByIDs(ctx context.Context, videoIDs []int64) (map[int64]*FeedCard, error)
	// GetStatsByIDs queries engagement counters for a batch of videos.
	GetStatsByIDs(ctx context.Context, videoIDs []int64) (map[int64]*FeedStat, error)
	// GetVideosStatusByIDs checks publication status for video IDs to filter hidden entries.
	GetVideosStatusByIDs(ctx context.Context, videoIDs []int64) (map[int64]int8, error)
	// CalculateFloor computes the minimum published video ID within the given duration window.
	CalculateFloor(ctx context.Context, duration time.Duration) (int64, error)
	// IncrViewCount increments the view count for a video atomically in MySQL.
	IncrViewCount(ctx context.Context, videoID int64) error
	// ListLikeRankVideos queries published videos ordered by like_count DESC, id DESC.
	ListLikeRankVideos(ctx context.Context, cursorLikeCount, cursorVideoID int64, limit int) ([]*LikeRankVideo, error)
}

// ExposureRepository stores client exposure impressions to prevent repeated recommendations.
type ExposureRepository interface {
	// RecordExposures records impression of video IDs for a viewer with 72h expiration.
	RecordExposures(ctx context.Context, viewerID int64, videoIDs []int64) error
	// IsExposed checks if a viewer has already been exposed to a video.
	IsExposed(ctx context.Context, viewerID int64, videoID int64) (bool, error)
	// FilterExposed takes a batch of candidate video IDs and returns only those that have not been exposed to the viewer.
	FilterExposed(ctx context.Context, viewerID int64, videoIDs []int64) ([]int64, error)
}

// FollowingFeedRepository defines storage contracts for the hybrid push-pull following feed.
type FollowingFeedRepository interface {
	// PushToInboxes writes videoID to the inbox ZSets of followerIDs in batch, trimmed to maxCapacity.
	PushToInboxes(ctx context.Context, followerIDs []int64, videoID int64, maxCapacity int) error
	// PushToAuthorOutbox writes videoID to the author's outbox ZSet, trimmed to maxCapacity.
	PushToAuthorOutbox(ctx context.Context, authorID int64, videoID int64, maxCapacity int) error
	// GetInboxVideoIDs retrieves video IDs from user's inbox ZSet with cursor pagination (strictly score < cursor).
	GetInboxVideoIDs(ctx context.Context, userID int64, cursor int64, limit int) ([]int64, error)
	// GetAuthorOutboxVideoIDs retrieves video IDs from author's outbox ZSet with cursor pagination (strictly score < cursor).
	GetAuthorOutboxVideoIDs(ctx context.Context, authorID int64, cursor int64, limit int) ([]int64, error)
	// BatchGetAuthorOutboxVideoIDs retrieves video IDs from multiple authors' outbox ZSets via a pipeline.
	BatchGetAuthorOutboxVideoIDs(ctx context.Context, authorIDs []int64, cursor int64, limit int) (map[int64][]int64, error)
	// CheckInboxExists checks whether the user's inbox ZSet currently exists in Redis.
	CheckInboxExists(ctx context.Context, userID int64) (bool, error)
	// PrewarmInbox rebuilds or updates user's inbox ZSet with given video IDs.
	PrewarmInbox(ctx context.Context, userID int64, videoIDs []int64, maxCapacity int) error
	// ListFollowingVideosFromDB queries published video IDs from MySQL for authors, ordered by id DESC.
	ListFollowingVideosFromDB(ctx context.Context, authorIDs []int64, cursor int64, limit int) ([]int64, error)
}

// HotTimelineStore manages Redis-based sliding minute buckets and snapshot aggregation for the hot feed.
type HotTimelineStore interface {
	// IncrScore increments or decrements the engagement score of a video in the target minute bucket.
	IncrScore(ctx context.Context, videoID int64, delta float64, occurredAt time.Time) error
	// ApplyEngagementOnce applies delta to the target minute bucket at most once per eventID and
	// reports whether this call was the one that applied it. It exists because ZINCRBY is not
	// idempotent: a redelivered event must not score the same like twice.
	ApplyEngagementOnce(ctx context.Context, eventID string, videoID int64, delta float64, occurredAt time.Time) (bool, error)
	// MergeWindow aggregates sliding minute buckets into a stable snapshot and purges non-positive scores.
	MergeWindow(ctx context.Context, asOf time.Time, windowMinutes int) (string, error)
	// ListBySnapshot retrieves video IDs from the specified asOf snapshot using offset and limit.
	ListBySnapshot(ctx context.Context, asOf time.Time, offset int, limit int) ([]int64, error)
	// GetSnapshotTotal returns the total count of valid items in the specified asOf snapshot.
	GetSnapshotTotal(ctx context.Context, asOf time.Time) (int64, error)
}

// RecallEngine provides multi-source video candidates retrieval for the recommendation feed.
type RecallEngine interface {
	// Recall retrieves candidate video IDs aggregated from hot, latest, and exploratory pools.
	//
	// viewerID is carried so the M11-01 interest-vector recall can filter candidates by the
	// viewer's tag profile without changing this contract again. Today's hot/latest/explore pools
	// are viewer-agnostic and ignore it; 0 means an anonymous viewer.
	Recall(ctx context.Context, viewerID int64, targetCount int, seed int64) ([]int64, error)
}

// VideoTagLoader supplies the tag chips attached to feed items. Implementations live in the tag
// read model; a feed service constructed without one simply returns items without tags.
type VideoTagLoader interface {
	// ListVideoTags returns display names per video ID.
	ListVideoTags(ctx context.Context, videoIDs []int64) (map[int64][]string, error)
}

// TagTimelineRepository resolves a tag to its published videos in reverse chronological order.
type TagTimelineRepository interface {
	// ListVideoIDsByTag returns a page of video IDs carrying the normalized tag name, the cursor to
	// pass for the next page (0 when exhausted) and whether more rows exist.
	ListVideoIDsByTag(ctx context.Context, tagName string, cursor int64, limit int) ([]int64, int64, bool, error)
}

// FavoriteChecker reports whether the viewer has favorited each video, so the interaction bar can
// render the collected state without an extra request per card. Implemented by the asset
// repository; a feed service built without one reports every card as not favorited.
type FavoriteChecker interface {
	BatchIsFavorited(ctx context.Context, userID int64, videoIDs []int64) (map[int64]bool, error)
}

// AuthorDiversifier ensures authors are diversified within a feed page using a sliding window.
type AuthorDiversifier interface {
	// Diversify filters and reorders video candidates such that adjacent videos from the same author
	// are separated by at least interval items, falling back gracefully if candidates are limited.
	Diversify(videoIDs []int64, authorMap map[int64]int64, limit int, interval int) []int64
}

