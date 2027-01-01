package moderation_test

import (
	"context"
	"errors"
	"testing"

	domainaccount "github.com/Tidehyc/gorangefeed/internal/domain/account"
	domainmoderation "github.com/Tidehyc/gorangefeed/internal/domain/moderation"
	domainvideo "github.com/Tidehyc/gorangefeed/internal/domain/video"
	servicemoderation "github.com/Tidehyc/gorangefeed/internal/service/moderation"
)

type errInjectReviewRepo struct {
	*mockReviewRepo
	getErr error
}

func (r *errInjectReviewRepo) GetTaskByVideoID(ctx context.Context, videoID int64) (*domainmoderation.ReviewTask, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	return r.mockReviewRepo.GetTaskByVideoID(ctx, videoID)
}

func TestAudit_M8_TakedownVideo(t *testing.T) {
	ctx := context.Background()

	t.Run("PostReview PendingHuman can be taken down directly", func(t *testing.T) {
		repo := newMockReviewRepo()
		videoRepo := &mockVideoRepoForMod{updatedStatus: make(map[int64]domainvideo.VideoStatus)}
		timelineRepo := &mockTimelineRepoForMod{}
		accountRepo := &mockAccountRepoForMod{userStatus: make(map[int64]domainaccount.UserStatus)}
		svc := servicemoderation.NewService(repo, nil, videoRepo, timelineRepo, accountRepo, nil, nil, nil)

		task, err := svc.SubmitVideoForReview(ctx, 601, domainmoderation.ReviewPolicyPostReview, "兼职刷单", "私聊")
		if err != nil {
			t.Fatalf("SubmitVideoForReview: %v", err)
		}
		if task.Status != domainmoderation.ReviewStatusPendingHuman {
			t.Fatalf("expected PendingHuman, got %v", task.Status)
		}

		if err := svc.TakedownVideo(ctx, 601, 999, "urgent legal notice"); err != nil {
			t.Fatalf("TakedownVideo from PendingHuman failed: %v", err)
		}
		if !task.IsTakedown() {
			t.Fatalf("expected task status Takedown, got %v", task.Status)
		}
		if videoRepo.updatedStatus[601] != domainvideo.VideoStatusHidden {
			t.Fatalf("expected video 601 hidden")
		}
		if len(timelineRepo.removedIDs) != 1 || timelineRepo.removedIDs[0] != 601 {
			t.Fatalf("expected video 601 removed from timeline, got %v", timelineRepo.removedIDs)
		}
		logs, _ := svc.ListAuditLogs(ctx, domainmoderation.TargetTypeVideo, 601, 10)
		if len(logs) == 0 || logs[len(logs)-1].Action != domainmoderation.ActionTakedown {
			t.Fatalf("expected ActionTakedown audit log, got %+v", logs)
		}
	})

	t.Run("invalid videoID returns ErrInvalidVideoID without panic", func(t *testing.T) {
		repo := newMockReviewRepo()
		svc := servicemoderation.NewService(repo, nil, nil, nil, nil, nil, nil, nil)
		err := svc.TakedownVideo(ctx, 0, 999, "bad id")
		if !errors.Is(err, domainmoderation.ErrInvalidVideoID) {
			t.Fatalf("expected ErrInvalidVideoID, got %v", err)
		}
	})

	t.Run("non-NotFound repo error is propagated instead of fabricating task", func(t *testing.T) {
		dbErr := errors.New("mysql timeout")
		repo := &errInjectReviewRepo{mockReviewRepo: newMockReviewRepo(), getErr: dbErr}
		svc := servicemoderation.NewService(repo, nil, nil, nil, nil, nil, nil, nil)

		err := svc.TakedownVideo(ctx, 602, 999, "reason")
		if !errors.Is(err, dbErr) {
			t.Fatalf("expected dbErr propagated, got %v", err)
		}
		if len(repo.tasks) != 0 {
			t.Fatalf("must not fabricate task on DB error, got %d tasks", len(repo.tasks))
		}
	})

	t.Run("Rejected task returns ErrTaskAlreadyProcessed", func(t *testing.T) {
		repo := newMockReviewRepo()
		videoRepo := &mockVideoRepoForMod{updatedStatus: make(map[int64]domainvideo.VideoStatus)}
		timelineRepo := &mockTimelineRepoForMod{}
		svc := servicemoderation.NewService(repo, nil, videoRepo, timelineRepo, nil, nil, nil, nil)

		if _, err := svc.SubmitVideoForReview(ctx, 603, domainmoderation.ReviewPolicyPostReview, "赌博", "违禁品"); err != nil {
			t.Fatalf("SubmitVideoForReview: %v", err)
		}
		err := svc.TakedownVideo(ctx, 603, 999, "redundant takedown")
		if !errors.Is(err, domainmoderation.ErrTaskAlreadyProcessed) {
			t.Fatalf("expected ErrTaskAlreadyProcessed, got %v", err)
		}
	})
}
