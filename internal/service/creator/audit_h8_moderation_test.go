package creator_test

import (
	"context"
	"errors"
	"testing"

	domaincreator "github.com/Tidehyc/gorangefeed/internal/domain/creator"
	domainfeed "github.com/Tidehyc/gorangefeed/internal/domain/feed"
	domainmoderation "github.com/Tidehyc/gorangefeed/internal/domain/moderation"
	domainvideo "github.com/Tidehyc/gorangefeed/internal/domain/video"
	servicecreator "github.com/Tidehyc/gorangefeed/internal/service/creator"
	servicefeed "github.com/Tidehyc/gorangefeed/internal/service/feed"
)

type spyVideoModerator struct {
	called   bool
	policy   domainmoderation.ReviewPolicy
	videoID  int64
	title    string
	desc     string
	task     *domainmoderation.ReviewTask
	err      error
}

func (s *spyVideoModerator) SubmitVideoForReview(_ context.Context, videoID int64, policy domainmoderation.ReviewPolicy, title, desc string) (*domainmoderation.ReviewTask, error) {
	s.called = true
	s.videoID = videoID
	s.policy = policy
	s.title = title
	s.desc = desc
	if s.err != nil {
		return nil, s.err
	}
	return s.task, nil
}

type spyFeedService struct {
	servicefeed.Service
	appendedIDs  []int64
	appendedSeqs []int64
}

func (s *spyFeedService) AppendTimelineWithSeq(_ context.Context, videoID int64, seq int64) error {
	s.appendedIDs = append(s.appendedIDs, videoID)
	s.appendedSeqs = append(s.appendedSeqs, seq)
	return nil
}

type trackingVideoRepoForMod struct {
	mockVideoRepoForSvc
	updatedStatus map[int64]domainvideo.VideoStatus
}

func (m *trackingVideoRepoForMod) UpdateStatus(_ context.Context, id int64, _ int64, status domainvideo.VideoStatus) error {
	if m.updatedStatus == nil {
		m.updatedStatus = make(map[int64]domainvideo.VideoStatus)
	}
	m.updatedStatus[id] = status
	return nil
}

func newDraftForH8(t *testing.T, svc servicecreator.Service, authorID int64, title, desc string) *domaincreator.Draft {
	t.Helper()
	d, err := svc.SaveDraft(context.Background(), authorID, servicecreator.SaveDraftRequest{
		Title:       title,
		Description: desc,
		PlayURL:     "/media/videos/101/20261230/clip.mp4",
		CoverURL:    "/media/covers/101/20261230/cover.jpg",
		DurationMs:  10000,
	})
	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	return d
}

func TestAudit_H8_PublishDraft_ModerationPolicy(t *testing.T) {
	ctx := context.Background()

	t.Run("clean draft auto-approved and appended to timeline", func(t *testing.T) {
		draftRepo := newMockDraftRepo()
		videoRepo := &trackingVideoRepoForMod{}
		feedSpy := &spyFeedService{}
		modSpy := &spyVideoModerator{
			task: &domainmoderation.ReviewTask{VideoID: 555, Policy: domainmoderation.ReviewPolicyPreReview, Status: domainmoderation.ReviewStatusApproved},
		}
		svc := servicecreator.NewService(
			draftRepo, newMockTaskRepoForSvc(), videoRepo, &mockSeqGen{}, nil, feedSpy,
			servicecreator.WithModeration(modSpy, domainmoderation.ReviewPolicyPreReview),
		)
		d := newDraftForH8(t, svc, 101, "阳光海边散步", "周末风景")
		v, err := svc.PublishDraft(ctx, d.ID, 101)
		if err != nil {
			t.Fatalf("PublishDraft: %v", err)
		}
		if !modSpy.called || modSpy.policy != domainmoderation.ReviewPolicyPreReview {
			t.Fatalf("expected moderator called with PreReview, got called=%v policy=%v", modSpy.called, modSpy.policy)
		}
		if v.Status != domainvideo.VideoStatusPublished {
			t.Fatalf("expected published status, got %v", v.Status)
		}
		if len(feedSpy.appendedIDs) != 1 || feedSpy.appendedIDs[0] != v.ID {
			t.Fatalf("expected video appended to timeline, got %v", feedSpy.appendedIDs)
		}
	})

	t.Run("high-risk draft rejected hidden and blocked from timeline", func(t *testing.T) {
		draftRepo := newMockDraftRepo()
		videoRepo := &trackingVideoRepoForMod{}
		feedSpy := &spyFeedService{}
		modSpy := &spyVideoModerator{
			task: &domainmoderation.ReviewTask{VideoID: 555, Policy: domainmoderation.ReviewPolicyPreReview, Status: domainmoderation.ReviewStatusRejected},
		}
		svc := servicecreator.NewService(
			draftRepo, newMockTaskRepoForSvc(), videoRepo, &mockSeqGen{}, nil, feedSpy,
			servicecreator.WithModeration(modSpy, domainmoderation.ReviewPolicyPreReview),
		)
		d := newDraftForH8(t, svc, 101, "线上赌博平台", "高额返现")
		v, err := svc.PublishDraft(ctx, d.ID, 101)
		if err != nil {
			t.Fatalf("PublishDraft: %v", err)
		}
		if v.Status != domainvideo.VideoStatusHidden {
			t.Fatalf("expected rejected video status hidden, got %v", v.Status)
		}
		if len(feedSpy.appendedIDs) != 0 {
			t.Fatalf("expected rejected video NOT appended to timeline, got %v", feedSpy.appendedIDs)
		}
	})

	t.Run("medium-risk draft under PreReview stays hidden and blocked from timeline", func(t *testing.T) {
		draftRepo := newMockDraftRepo()
		videoRepo := &trackingVideoRepoForMod{}
		feedSpy := &spyFeedService{}
		modSpy := &spyVideoModerator{
			task: &domainmoderation.ReviewTask{VideoID: 555, Policy: domainmoderation.ReviewPolicyPreReview, Status: domainmoderation.ReviewStatusPendingHuman},
		}
		svc := servicecreator.NewService(
			draftRepo, newMockTaskRepoForSvc(), videoRepo, &mockSeqGen{}, nil, feedSpy,
			servicecreator.WithModeration(modSpy, domainmoderation.ReviewPolicyPreReview),
		)
		d := newDraftForH8(t, svc, 101, "兼职刷单日入过万", "私聊")
		v, err := svc.PublishDraft(ctx, d.ID, 101)
		if err != nil {
			t.Fatalf("PublishDraft: %v", err)
		}
		if v.Status != domainvideo.VideoStatusHidden {
			t.Fatalf("expected PreReview pending video hidden, got %v", v.Status)
		}
		if len(feedSpy.appendedIDs) != 0 {
			t.Fatalf("expected PreReview pending video NOT appended to timeline, got %v", feedSpy.appendedIDs)
		}
	})

	t.Run("medium-risk draft under PostReview stays published and appended to timeline", func(t *testing.T) {
		draftRepo := newMockDraftRepo()
		videoRepo := &trackingVideoRepoForMod{}
		feedSpy := &spyFeedService{}
		modSpy := &spyVideoModerator{
			task: &domainmoderation.ReviewTask{VideoID: 555, Policy: domainmoderation.ReviewPolicyPostReview, Status: domainmoderation.ReviewStatusPendingHuman},
		}
		svc := servicecreator.NewService(
			draftRepo, newMockTaskRepoForSvc(), videoRepo, &mockSeqGen{}, nil, feedSpy,
			servicecreator.WithModeration(modSpy, domainmoderation.ReviewPolicyPostReview),
		)
		d := newDraftForH8(t, svc, 101, "兼职刷单日入过万", "私聊")
		v, err := svc.PublishDraft(ctx, d.ID, 101)
		if err != nil {
			t.Fatalf("PublishDraft: %v", err)
		}
		if v.Status != domainvideo.VideoStatusPublished {
			t.Fatalf("expected PostReview pending video published, got %v", v.Status)
		}
		if len(feedSpy.appendedIDs) != 1 || feedSpy.appendedIDs[0] != v.ID {
			t.Fatalf("expected PostReview pending video appended to timeline, got %v", feedSpy.appendedIDs)
		}
	})

	t.Run("moderation error under PreReview fails closed", func(t *testing.T) {
		draftRepo := newMockDraftRepo()
		videoRepo := &trackingVideoRepoForMod{}
		feedSpy := &spyFeedService{}
		modSpy := &spyVideoModerator{err: errors.New("moderation db down")}
		svc := servicecreator.NewService(
			draftRepo, newMockTaskRepoForSvc(), videoRepo, &mockSeqGen{}, nil, feedSpy,
			servicecreator.WithModeration(modSpy, domainmoderation.ReviewPolicyPreReview),
		)
		d := newDraftForH8(t, svc, 101, "普通视频", "描述")
		v, err := svc.PublishDraft(ctx, d.ID, 101)
		if err != nil {
			t.Fatalf("PublishDraft: %v", err)
		}
		if v.Status != domainvideo.VideoStatusHidden {
			t.Fatalf("expected fail-closed video status hidden, got %v", v.Status)
		}
		if videoRepo.updatedStatus[v.ID] != domainvideo.VideoStatusHidden {
			t.Fatalf("expected videoRepo.UpdateStatus(Hidden) called on fail-closed")
		}
		if len(feedSpy.appendedIDs) != 0 {
			t.Fatalf("expected fail-closed video NOT appended to timeline, got %v", feedSpy.appendedIDs)
		}
		_ = domainfeed.DefaultLimit
	})
}
