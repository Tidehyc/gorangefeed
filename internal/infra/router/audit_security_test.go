package router

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestAudit_MountMediaRoutes_BlocksTmpAndSetsNoSniff verifies that unvalidated chunk files under
// uploads/tmp are never exposed on /media (same-origin stored XSS) and nosniff header is set.
func TestAudit_MountMediaRoutes_BlocksTmpAndSetsNoSniff(t *testing.T) {
	mediaDir := t.TempDir()
	tmpChunkDir := filepath.Join(mediaDir, "tmp", "sess1")
	if err := os.MkdirAll(tmpChunkDir, 0o755); err != nil {
		t.Fatalf("mkdir tmp chunk dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpChunkDir, "0"), []byte("<html><script>alert(1)</script></html>"), 0o644); err != nil {
		t.Fatalf("write html chunk: %v", err)
	}

	videoDir := filepath.Join(mediaDir, "videos", "1")
	if err := os.MkdirAll(videoDir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(videoDir, "a.mp4"), []byte("0000ftypmp42"), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}

	r := NewRouter(DependencyChecks{})
	MountMediaRoutes(r, mediaDir)

	// 1. /media/tmp/sess1/0 must NOT be served.
	wTmp := httptest.NewRecorder()
	r.ServeHTTP(wTmp, httptest.NewRequest(http.MethodGet, "/media/tmp/sess1/0", nil))
	if wTmp.Code != http.StatusNotFound {
		t.Fatalf("GET /media/tmp/sess1/0 status = %d (Content-Type=%q), want 404", wTmp.Code, wTmp.Header().Get("Content-Type"))
	}

	// 2. Valid public media under /media/videos/... must succeed with X-Content-Type-Options: nosniff.
	wVid := httptest.NewRecorder()
	r.ServeHTTP(wVid, httptest.NewRequest(http.MethodGet, "/media/videos/1/a.mp4", nil))
	if wVid.Code != http.StatusOK {
		t.Fatalf("GET /media/videos/1/a.mp4 status = %d, want 200", wVid.Code)
	}
	if got := wVid.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
}
