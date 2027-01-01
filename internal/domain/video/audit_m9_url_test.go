package video

import (
	"errors"
	"strings"
	"testing"
)

func TestAudit_M9_ValidateMediaURLs(t *testing.T) {
	t.Run("default PlayURL allows only /media/videos/", func(t *testing.T) {
		valid := []string{
			"/media/videos/101/20261230/abc.mp4",
			"/media/videos/bench_1.mp4",
		}
		for _, u := range valid {
			if err := ValidatePlayURL(u); err != nil {
				t.Errorf("expected PlayURL %q valid, got %v", u, err)
			}
		}

		invalid := []string{
			"",
			"/media/videos/",
			"/media/videos/../secret.mp4",
			"/media/videos/%2e%2e/secret.mp4",
			"/media/videos/\\evil.mp4",
			"/media/videos//double.mp4",
			"/media/covers/101/a.mp4",
			"javascript:alert(1)",
			"data:text/html,<script>",
			"file:///etc/passwd",
			"//evil.com/x.mp4",
			"http://example.com/a.mp4",
			"https://evil.com/a.mp4",
			"/media/videos/101/bad\r\n.mp4",
			"/media/videos/101/bad space.mp4",
			"/media/videos/" + strings.Repeat("a", MaxPlayURLLength) + ".mp4",
		}
		for _, u := range invalid {
			if err := ValidatePlayURL(u); err == nil {
				t.Errorf("expected PlayURL %q rejected, got nil", u)
			}
		}
	})

	t.Run("default CoverURL allows empty or /media/covers/", func(t *testing.T) {
		for _, u := range []string{"", "/media/covers/101/20261230/a.jpg"} {
			if err := ValidateCoverURL(u); err != nil {
				t.Errorf("expected CoverURL %q valid, got %v", u, err)
			}
		}
		for _, u := range []string{
			"/media/covers/",
			"/media/covers/../a.jpg",
			"/media/covers/%2e%2e/a.jpg",
			"/media/videos/101/a.jpg",
			"http://example.com/cover.jpg",
			"https://evil.com/cover.jpg",
			"javascript:alert(1)",
		} {
			if err := ValidateCoverURL(u); err == nil {
				t.Errorf("expected CoverURL %q rejected, got nil", u)
			}
		}
	})

	t.Run("CDN prefix whitelist enforces exact host and path boundary over https", func(t *testing.T) {
		allow := []string{"https://cdn.gorangefeed.com/media/"}
		if err := ValidatePlayURL("https://cdn.gorangefeed.com/media/v1.mp4", allow...); err != nil {
			t.Fatalf("expected allowed CDN URL valid, got %v", err)
		}
		if err := ValidatePlayURL("https://CDN.GORANGEFEED.COM/media/v1.mp4", allow...); err != nil {
			t.Fatalf("expected case-insensitive host valid, got %v", err)
		}
		for _, bad := range []string{
			"https://cdn.gorangefeed.com.evil.com/media/v1.mp4",
			"https://cdn.gorangefeed.com/media-evil/v1.mp4",
			"http://cdn.gorangefeed.com/media/v1.mp4",
			"https://cdn.gorangefeed.com/media/../secret.mp4",
			"https://cdn.gorangefeed.com/media/",
			"https://user:pass@cdn.gorangefeed.com/media/v1.mp4",
		} {
			if err := ValidatePlayURL(bad, allow...); err == nil {
				t.Errorf("expected CDN URL %q rejected, got nil", bad)
			}
		}
	})

	t.Run("Video.Validate checks URL lengths and whitelist", func(t *testing.T) {
		v := Video{
			AuthorID: 1,
			Title:    "Title",
			PlayURL:  "http://evil.com/x.mp4",
		}
		if err := v.Validate(); !errors.Is(err, ErrInvalidPlayURL) {
			t.Fatalf("expected ErrInvalidPlayURL, got %v", err)
		}
		v.PlayURL = "/media/videos/1/a.mp4"
		v.CoverURL = "javascript:alert(1)"
		if err := v.Validate(); !errors.Is(err, ErrInvalidCoverURL) {
			t.Fatalf("expected ErrInvalidCoverURL, got %v", err)
		}
	})
}
