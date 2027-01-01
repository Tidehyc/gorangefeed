package creator

import (
	"errors"
	"testing"
	"time"
)

func TestAudit_M9_CreatorURLWhitelist(t *testing.T) {
	t.Run("Draft.ValidateForSave allows empty but rejects malicious URLs", func(t *testing.T) {
		d := &Draft{AuthorID: 1, Title: "draft"}
		if err := d.ValidateForSave(); err != nil {
			t.Fatalf("empty draft URLs should be allowed, got %v", err)
		}
		d.PlayURL = "javascript:alert(1)"
		if err := d.ValidateForSave(); !errors.Is(err, ErrInvalidDraftPlayURL) {
			t.Fatalf("expected ErrInvalidDraftPlayURL, got %v", err)
		}
		d.PlayURL = "/media/videos/1/a.mp4"
		d.CoverURL = "http://evil.com/cover.jpg"
		if err := d.ValidateForSave(); !errors.Is(err, ErrInvalidDraftCoverURL) {
			t.Fatalf("expected ErrInvalidDraftCoverURL, got %v", err)
		}
	})

	t.Run("Draft.ValidateForPublish supports CDN allowlist", func(t *testing.T) {
		d := &Draft{
			AuthorID: 1,
			Title:    "draft",
			PlayURL:  "https://cdn.gorangefeed.com/videos/1.mp4",
			CoverURL: "https://cdn.gorangefeed.com/covers/1.jpg",
		}
		if err := d.ValidateForPublish(); !errors.Is(err, ErrInvalidDraftPlayURL) {
			t.Fatalf("expected ErrInvalidDraftPlayURL without CDN allowlist, got %v", err)
		}
		if err := d.ValidateForPublishWithCDNPrefixes([]string{"https://cdn.gorangefeed.com/"}); err != nil {
			t.Fatalf("expected allowed with CDN allowlist, got %v", err)
		}
	})

	t.Run("ScheduledTask.Validate rejects invalid URLs", func(t *testing.T) {
		now := time.Now().UTC()
		task := &ScheduledTask{
			TaskID:      "t-1",
			AuthorID:    1,
			Title:       "sched",
			PlayURL:     "http://example.com/play.mp4",
			ScheduledAt: now.Add(10 * time.Minute),
		}
		if err := task.Validate(now); !errors.Is(err, ErrInvalidDraftPlayURL) {
			t.Fatalf("expected ErrInvalidDraftPlayURL, got %v", err)
		}
		task.PlayURL = "/media/videos/1/a.mp4"
		task.CoverURL = "data:image/svg+xml,<svg>"
		if err := task.Validate(now); !errors.Is(err, ErrInvalidDraftCoverURL) {
			t.Fatalf("expected ErrInvalidDraftCoverURL, got %v", err)
		}
	})
}
