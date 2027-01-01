package scheduler_test

import (
	"context"
	"errors"
	"testing"
	"time"

	domaincreator "github.com/Tidehyc/gorangefeed/internal/domain/creator"
	domainmoderation "github.com/Tidehyc/gorangefeed/internal/domain/moderation"
	domainvideo "github.com/Tidehyc/gorangefeed/internal/domain/video"
	infrascheduler "github.com/Tidehyc/gorangefeed/internal/infra/scheduler"
	"github.com/redis/go-redis/v9"
)

type stubCmdable struct {
	redis.Cmdable
	dueIDs []string
}

func (s *stubCmdable) ZRangeByScore(_ context.Context, _ string, _ *redis.ZRangeBy) *redis.StringSliceCmd {
	cmd := redis.NewStringSliceCmd(context.Background())
	cmd.SetVal(s.dueIDs)
	return cmd
}

func (s *stubCmdable) SetNX(_ context.Context, _ string, _ interface{}, _ time.Duration) *redis.BoolCmd {
	cmd := redis.NewBoolCmd(context.Background())
	cmd.SetVal(true)
	return cmd
}

func (s *stubCmdable) ZRem(_ context.Context, _ string, _ ...interface{}) *redis.IntCmd {
	cmd := redis.NewIntCmd(context.Background())
	cmd.SetVal(1)
	return cmd
}

func (s *stubCmdable) EvalSha(_ context.Context, _ string, _ []string, _ ...interface{}) *redis.Cmd {
	cmd := redis.NewCmd(context.Background())
	cmd.SetVal(int64(1))
	return cmd
}

func (s *stubCmdable) Eval(_ context.Context, _ string, _ []string, _ ...interface{}) *redis.Cmd {
	cmd := redis.NewCmd(context.Background())
	cmd.SetVal(int64(1))
	return cmd
}

type stubPageCache struct {
	deleted []string
}

func (p *stubPageCache) GetPage(context.Context, string) (*[]byte, error) { return nil, nil }
func (p *stubPageCache) SetPage(context.Context, string, []byte, time.Duration) error {
	return nil
}
func (p *stubPageCache) DeletePage(_ context.Context, key string) error {
	p.deleted = append(p.deleted, key)
	return nil
}

type spySchedulerModerator struct {
	called  bool
	policy  domainmoderation.ReviewPolicy
	videoID int64
	task    *domainmoderation.ReviewTask
	err     error
}

func (m *spySchedulerModerator) SubmitVideoForReview(_ context.Context, videoID int64, policy domainmoderation.ReviewPolicy, _, _ string) (*domainmoderation.ReviewTask, error) {
	m.called = true
	m.videoID = videoID
	m.policy = policy
	if m.err != nil {
		return nil, m.err
	}
	return m.task, nil
}

type spySchedulerSeqGen struct{ seq int64 }

func (g *spySchedulerSeqGen) NextPublishSeq(context.Context) (int64, error) {
	g.seq++
	return g.seq, nil
}
func (g *spySchedulerSeqGen) GetCurrentSeq(context.Context) (int64, error) { return g.seq, nil }
func (g *spySchedulerSeqGen) InitializeSequence(context.Context, int64) error {
	return nil
}

type trackingVideoRepoForSched struct {
	mockVideoRepoForScheduler
	updatedStatus map[int64]domainvideo.VideoStatus
}

func (m *trackingVideoRepoForSched) UpdateStatus(_ context.Context, id int64, _ int64, status domainvideo.VideoStatus) error {
	if m.updatedStatus == nil {
		m.updatedStatus = make(map[int64]domainvideo.VideoStatus)
	}
	m.updatedStatus[id] = status
	return nil
}

func TestAudit_H8_DelayedScheduler_ModerationGate(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name           string
		policy         domainmoderation.ReviewPolicy
		modTask        *domainmoderation.ReviewTask
		modErr         error
		wantAppended   bool
		wantHiddenCall bool
	}{
		{
			name:         "clean task appends to timeline",
			policy:       domainmoderation.ReviewPolicyPreReview,
			modTask:      &domainmoderation.ReviewTask{Status: domainmoderation.ReviewStatusApproved},
			wantAppended: true,
		},
		{
			name:         "high-risk rejected blocks timeline",
			policy:       domainmoderation.ReviewPolicyPreReview,
			modTask:      &domainmoderation.ReviewTask{Status: domainmoderation.ReviewStatusRejected},
			wantAppended: false,
		},
		{
			name:         "medium-risk under PreReview blocks timeline",
			policy:       domainmoderation.ReviewPolicyPreReview,
			modTask:      &domainmoderation.ReviewTask{Status: domainmoderation.ReviewStatusPendingHuman},
			wantAppended: false,
		},
		{
			name:         "medium-risk under PostReview still appends",
			policy:       domainmoderation.ReviewPolicyPostReview,
			modTask:      &domainmoderation.ReviewTask{Status: domainmoderation.ReviewStatusPendingHuman},
			wantAppended: true,
		},
		{
			name:           "moderation error under PreReview fails closed",
			policy:         domainmoderation.ReviewPolicyPreReview,
			modErr:         errors.New("boom"),
			wantAppended:   false,
			wantHiddenCall: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			taskRepo := newMockTaskRepo()
			_ = taskRepo.Create(ctx, &domaincreator.ScheduledTask{
				TaskID:      "task-h8-1",
				AuthorID:    101,
				Title:       "scheduled test",
				Description: "desc",
				PlayURL:     "/media/videos/101/20261230/a.mp4",
				ScheduledAt: time.Now().UTC().Add(-time.Second),
				Status:      domaincreator.ScheduledStatusScheduled,
			})
			videoRepo := &trackingVideoRepoForSched{}
			timelineRepo := &mockTimelineRepoForScheduler{}
			seqGen := &spySchedulerSeqGen{seq: 10}
			modSpy := &spySchedulerModerator{task: tc.modTask, err: tc.modErr}

			sched := infrascheduler.NewDelayedScheduler(
				&stubCmdable{dueIDs: []string{"task-h8-1"}},
				taskRepo, videoRepo, nil, seqGen, timelineRepo, nil, nil,
			)
			sched.SetModeration(modSpy, tc.policy)

			count, err := sched.ProcessDueTasks(ctx)
			if err != nil {
				t.Fatalf("ProcessDueTasks: %v", err)
			}
			if count != 1 {
				t.Fatalf("expected 1 executed task, got %d", count)
			}
			if !modSpy.called || modSpy.policy != tc.policy {
				t.Fatalf("expected moderator called with %v, got called=%v policy=%v", tc.policy, modSpy.called, modSpy.policy)
			}
			appended := timelineRepo.appendedID != 0
			if appended != tc.wantAppended {
				t.Fatalf("timeline appended=%v, want %v", appended, tc.wantAppended)
			}
			if tc.wantHiddenCall && videoRepo.updatedStatus[videoRepo.createdVideo.ID] != domainvideo.VideoStatusHidden {
				t.Fatalf("expected videoRepo.UpdateStatus(Hidden) on fail-closed")
			}
		})
	}
}
