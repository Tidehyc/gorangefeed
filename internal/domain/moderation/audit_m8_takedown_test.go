package moderation

import (
	"testing"
)

func TestAudit_M8_ReviewTask_TakedownStates(t *testing.T) {
	t.Run("PendingHuman can be taken down directly", func(t *testing.T) {
		task, err := NewReviewTask(501, ReviewPolicyPostReview)
		if err != nil {
			t.Fatalf("NewReviewTask: %v", err)
		}
		if err := task.ApplyMachineResult(40, []string{"suspicious"}); err != nil {
			t.Fatalf("ApplyMachineResult: %v", err)
		}
		if task.Status != ReviewStatusPendingHuman {
			t.Fatalf("expected PendingHuman, got %v", task.Status)
		}
		if err := task.Takedown(900, "urgent compliance takedown"); err != nil {
			t.Fatalf("expected Takedown from PendingHuman to succeed, got %v", err)
		}
		if !task.IsTakedown() || task.ReviewerID != 900 || task.ReviewNote != "urgent compliance takedown" {
			t.Fatalf("unexpected task after takedown: %+v", task)
		}
	})

	t.Run("PendingMachine can be taken down directly", func(t *testing.T) {
		task, _ := NewReviewTask(502, ReviewPolicyPostReview)
		if err := task.Takedown(901, "manual override before scan"); err != nil {
			t.Fatalf("expected Takedown from PendingMachine to succeed, got %v", err)
		}
		if !task.IsTakedown() || task.ReviewerID != 901 {
			t.Fatalf("unexpected task after takedown: %+v", task)
		}
	})

	t.Run("Rejected cannot be taken down", func(t *testing.T) {
		task, _ := NewReviewTask(503, ReviewPolicyPostReview)
		_ = task.ApplyMachineResult(85, []string{"prohibited"})
		if err := task.Takedown(902, "already rejected"); err != ErrTaskAlreadyProcessed {
			t.Fatalf("expected ErrTaskAlreadyProcessed, got %v", err)
		}
	})

	t.Run("Takedown cannot be repeated", func(t *testing.T) {
		task, _ := NewReviewTask(504, ReviewPolicyPostReview)
		_ = task.ApplyMachineResult(0, nil)
		if err := task.Takedown(903, "first"); err != nil {
			t.Fatalf("first Takedown: %v", err)
		}
		if err := task.Takedown(903, "second"); err != ErrTaskAlreadyProcessed {
			t.Fatalf("expected ErrTaskAlreadyProcessed on repeat, got %v", err)
		}
	})
}
