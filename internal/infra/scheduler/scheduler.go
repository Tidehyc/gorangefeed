package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	domaincreator "github.com/Tidehyc/gorangefeed/internal/domain/creator"
	domainfeed "github.com/Tidehyc/gorangefeed/internal/domain/feed"
	domainmoderation "github.com/Tidehyc/gorangefeed/internal/domain/moderation"
	domainoutbox "github.com/Tidehyc/gorangefeed/internal/domain/outbox"
	domainvideo "github.com/Tidehyc/gorangefeed/internal/domain/video"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	DefaultDelayQueueKey   = "schedule:delay_queue:tasks"
	DefaultLockKeyPrefix   = "lock:schedule:task:"
	DefaultPollInterval    = 1 * time.Second
	DefaultLockExpiry      = 30 * time.Second
)

// Config configures the delayed scheduler behavior.
type Config struct {
	QueueKey      string
	LockKeyPrefix string
	PollInterval  time.Duration
}

// VideoModerator submits a scheduled video for content compliance scanning before timeline exposure.
type VideoModerator interface {
	SubmitVideoForReview(ctx context.Context, videoID int64, policy domainmoderation.ReviewPolicy, title, desc string) (*domainmoderation.ReviewTask, error)
}

// DelayedScheduler handles the execution of scheduled publish tasks using Redis ZSets
// and distributed locking for mutual exclusion across worker replicas.
type DelayedScheduler struct {
	rdb          redis.Cmdable
	queueKey     string
	lockPrefix   string
	pollInterval time.Duration
	workerID     string

	taskRepo     domaincreator.ScheduledTaskRepository
	videoRepo    domainvideo.Repository
	draftRepo    domaincreator.DraftRepository
	seqGen       domaincreator.SequenceGenerator
	timelineRepo domainfeed.TimelineRepository
	pageCache    domainfeed.PageCacheRepository

	moderator    VideoModerator
	reviewPolicy domainmoderation.ReviewPolicy

	onPublishedHook func(ctx context.Context, videoID int64, publishSeq int64)

	stopCh  chan struct{}
	wg      sync.WaitGroup
	mu      sync.Mutex
	running bool
}

// NewDelayedScheduler creates a new DelayedScheduler instance.
func NewDelayedScheduler(
	rdb redis.Cmdable,
	taskRepo domaincreator.ScheduledTaskRepository,
	videoRepo domainvideo.Repository,
	draftRepo domaincreator.DraftRepository,
	seqGen domaincreator.SequenceGenerator,
	timelineRepo domainfeed.TimelineRepository,
	pageCache domainfeed.PageCacheRepository,
	cfg *Config,
) *DelayedScheduler {
	queueKey := DefaultDelayQueueKey
	lockPrefix := DefaultLockKeyPrefix
	pollInterval := DefaultPollInterval

	if cfg != nil {
		if cfg.QueueKey != "" {
			queueKey = cfg.QueueKey
		}
		if cfg.LockKeyPrefix != "" {
			lockPrefix = cfg.LockKeyPrefix
		}
		if cfg.PollInterval > 0 {
			pollInterval = cfg.PollInterval
		}
	}

	return &DelayedScheduler{
		rdb:          rdb,
		queueKey:     queueKey,
		lockPrefix:   lockPrefix,
		pollInterval: pollInterval,
		workerID:     uuid.NewString(),
		taskRepo:     taskRepo,
		videoRepo:    videoRepo,
		draftRepo:    draftRepo,
		seqGen:       seqGen,
		timelineRepo: timelineRepo,
		pageCache:    pageCache,
		stopCh:       make(chan struct{}),
	}
}

// SetOnPublishedHook allows wiring an optional hook invoked when a scheduled video is published.
func (s *DelayedScheduler) SetOnPublishedHook(hook func(ctx context.Context, videoID int64, publishSeq int64)) {
	s.mu.Lock()
	s.onPublishedHook = hook
	s.mu.Unlock()
}

// SetModeration wires content moderation into scheduled publishing with policy (defaults to PreReview).
func (s *DelayedScheduler) SetModeration(moderator VideoModerator, policy domainmoderation.ReviewPolicy) {
	if policy != domainmoderation.ReviewPolicyPreReview && policy != domainmoderation.ReviewPolicyPostReview {
		policy = domainmoderation.ReviewPolicyPreReview
	}
	s.mu.Lock()
	s.moderator = moderator
	s.reviewPolicy = policy
	s.mu.Unlock()
}

// Enqueue adds a task ID to the Redis delay sorted set scored by its target Unix timestamp.
func (s *DelayedScheduler) Enqueue(ctx context.Context, taskID string, scheduledAt time.Time) error {
	if taskID == "" {
		return errors.New("taskID cannot be empty")
	}
	err := s.rdb.ZAdd(ctx, s.queueKey, redis.Z{
		Score:  float64(scheduledAt.Unix()),
		Member: taskID,
	}).Err()
	if err != nil {
		return fmt.Errorf("redis enqueue scheduled task error (%s): %w", taskID, err)
	}
	return nil
}

// Remove removes a task ID from the Redis delay sorted set (e.g. upon cancellation).
func (s *DelayedScheduler) Remove(ctx context.Context, taskID string) error {
	if taskID == "" {
		return errors.New("taskID cannot be empty")
	}
	err := s.rdb.ZRem(ctx, s.queueKey, taskID).Err()
	if err != nil {
		return fmt.Errorf("redis remove scheduled task error (%s): %w", taskID, err)
	}
	return nil
}

// ProcessDueTasks scans for due tasks, acquires locks, executes publication atomically, and returns count.
func (s *DelayedScheduler) ProcessDueTasks(ctx context.Context) (int, error) {
	now := time.Now().UTC()
	nowScore := strconv.FormatInt(now.Unix(), 10)

	// 1. Scan due tasks from Redis ZSet
	taskIDs, err := s.rdb.ZRangeByScore(ctx, s.queueKey, &redis.ZRangeBy{
		Min:    "-inf",
		Max:    nowScore,
		Offset: 0,
		Count:  20,
	}).Result()
	if err != nil {
		return 0, fmt.Errorf("scan redis due tasks error: %w", err)
	}

	// 2. MySQL fallback scan: ensure no tasks are missed if Redis was restarted
	if s.taskRepo != nil {
		dbDue, dbErr := s.taskRepo.ListDueTasks(ctx, now, 20)
		if dbErr == nil && len(dbDue) > 0 {
			seen := make(map[string]bool, len(taskIDs))
			for _, id := range taskIDs {
				seen[id] = true
			}
			for _, t := range dbDue {
				if !seen[t.TaskID] {
					taskIDs = append(taskIDs, t.TaskID)
				}
			}
		}
	}

	if len(taskIDs) == 0 {
		return 0, nil
	}

	executedCount := 0
	for _, taskID := range taskIDs {
		executed, procErr := s.processSingleTask(ctx, taskID)
		if procErr != nil {
			// Log and continue to next task without breaking the whole loop
			continue
		}
		if executed {
			executedCount++
		}
	}

	return executedCount, nil
}

func (s *DelayedScheduler) processSingleTask(ctx context.Context, taskID string) (bool, error) {
	lockKey := s.lockPrefix + taskID

	// 1. Acquire Redis distributed lock
	locked, err := s.rdb.SetNX(ctx, lockKey, s.workerID, DefaultLockExpiry).Result()
	if err != nil || !locked {
		return false, nil // Another worker is actively handling this task
	}
	defer s.releaseLock(ctx, lockKey)

	// 2. Atomic CAS state check in MySQL (status: scheduled -> executing)
	acquired, err := s.taskRepo.AcquireDueTask(ctx, taskID)
	if err != nil {
		return false, fmt.Errorf("acquire task CAS error (%s): %w", taskID, err)
	}
	if !acquired {
		// Task was already executed, canceled, or acquired by another process
		_ = s.Remove(ctx, taskID)
		return false, nil
	}

	// Task successfully acquired by this worker! Remove from Redis delay queue
	_ = s.Remove(ctx, taskID)

	// 3. Load task metadata
	task, err := s.taskRepo.GetByTaskID(ctx, taskID)
	if err != nil {
		_ = s.taskRepo.MarkFailed(ctx, taskID, fmt.Sprintf("fetch task details error: %v", err))
		return false, err
	}

	// 4. Generate monotonic publish sequence
	var publishSeq int64
	if s.seqGen != nil {
		seq, seqErr := s.seqGen.NextPublishSeq(ctx)
		if seqErr != nil {
			_ = s.taskRepo.MarkFailed(ctx, taskID, fmt.Sprintf("generate sequence error: %v", seqErr))
			return false, seqErr
		}
		publishSeq = seq
	}

	// 5. Insert video row and create outbox event
	video := &domainvideo.Video{
		AuthorID:    task.AuthorID,
		Title:       task.Title,
		Description: task.Description,
		CoverURL:    task.CoverURL,
		PlayURL:     task.PlayURL,
		DurationMs:  task.DurationMs,
		Status:      domainvideo.VideoStatusPublished,
		PublishSeq:  publishSeq,
		PublishedAt: time.Now().UTC(),
	}
	stats := &domainvideo.VideoStats{
		LikeCount:    0,
		CommentCount: 0,
		ViewCount:    0,
	}

	outboxEvent, _ := domainoutbox.NewEvent(domainoutbox.EventTypeVideoPublished, map[string]any{
		"author_id": task.AuthorID,
	})

	if err := s.videoRepo.CreateWithStatsAndOutbox(ctx, video, stats, outboxEvent); err != nil {
		_ = s.taskRepo.MarkFailed(ctx, taskID, fmt.Sprintf("create video error: %v", err))
		return false, err
	}

	// 6. Update scheduled task as published
	if err := s.taskRepo.MarkPublished(ctx, taskID, video.ID); err != nil {
		return false, err
	}

	// 7. Update linked draft status if present
	if task.DraftID != nil && *task.DraftID > 0 && s.draftRepo != nil {
		if draft, draftErr := s.draftRepo.GetByID(ctx, *task.DraftID); draftErr == nil && draft != nil {
			draft.MarkPublished()
			_ = s.draftRepo.Update(ctx, draft)
		}
	}

	// 8. Run content moderation gate before exposing to the global feed timeline
	allowTimeline := true
	s.mu.Lock()
	moderator := s.moderator
	policy := s.reviewPolicy
	s.mu.Unlock()
	if policy != domainmoderation.ReviewPolicyPreReview && policy != domainmoderation.ReviewPolicyPostReview {
		policy = domainmoderation.ReviewPolicyPreReview
	}
	if moderator != nil {
		modTask, modErr := moderator.SubmitVideoForReview(ctx, video.ID, policy, video.Title, video.Description)
		if modErr != nil {
			slog.Warn("scheduled publish moderation failed", "task_id", taskID, "video_id", video.ID, "policy", policy, "error", modErr)
			if policy == domainmoderation.ReviewPolicyPreReview {
				allowTimeline = false
				video.Hide()
				if err := s.videoRepo.UpdateStatus(ctx, video.ID, 0, domainvideo.VideoStatusHidden); err != nil {
					slog.Warn("failed to hide scheduled video after PreReview moderation error", "video_id", video.ID, "error", err)
				}
			}
		} else if modTask != nil && (modTask.IsRejected() || (policy == domainmoderation.ReviewPolicyPreReview && modTask.IsPending())) {
			allowTimeline = false
			video.Hide()
		}
	}

	// 9. Append to Redis global feed timeline with publishSeq when allowed by moderation
	if allowTimeline {
		if s.timelineRepo != nil {
			_ = s.timelineRepo.AppendWithSeq(ctx, video.ID, publishSeq)
		}
		if s.pageCache != nil {
			_ = s.pageCache.DeletePage(ctx, "feed:page:global:public:0:10:v1")
			_ = s.pageCache.DeletePage(ctx, "feed:page:global:public:0:3:v1")
			_ = s.pageCache.DeletePage(ctx, "feed:page:global:public:0:2:v1")
		}
	}

	s.mu.Lock()
	hook := s.onPublishedHook
	s.mu.Unlock()
	if hook != nil {
		hook(ctx, video.ID, publishSeq)
	}

	return true, nil
}

var releaseLockScript = redis.NewScript(`
if redis.call("get", KEYS[1]) == ARGV[1] then
	return redis.call("del", KEYS[1])
end
return 0
`)

func (s *DelayedScheduler) releaseLock(_ context.Context, lockKey string) {
	relCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = releaseLockScript.Run(relCtx, s.rdb, []string{lockKey}, s.workerID).Err()
}

// Start launches the background scheduler loop.
func (s *DelayedScheduler) Start(ctx context.Context) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	stopCh := make(chan struct{})
	s.stopCh = stopCh
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(s.pollInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-stopCh:
				return
			case <-ticker.C:
				_, _ = s.ProcessDueTasks(ctx)
			}
		}
	}()
}

// Stop gracefully shuts down the background scheduler loop.
func (s *DelayedScheduler) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	close(s.stopCh)
	s.mu.Unlock()

	s.wg.Wait()
}
