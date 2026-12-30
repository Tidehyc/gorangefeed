package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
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

// TestAudit_NewRouter_IgnoresSpoofedXForwardedForByDefault verifies that Gin does not trust
// arbitrary X-Forwarded-For headers when TrustedProxies is unset.
func TestAudit_NewRouter_IgnoresSpoofedXForwardedForByDefault(t *testing.T) {
	r := NewRouter(DependencyChecks{})
	var gotIP string
	r.GET("/test-client-ip", func(c *gin.Context) {
		gotIP = c.ClientIP()
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/test-client-ip", nil)
	req.RemoteAddr = "198.51.100.10:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if gotIP != "198.51.100.10" {
		t.Fatalf("default ClientIP() = %q, want %q (spoofed X-Forwarded-For must be ignored)", gotIP, "198.51.100.10")
	}

	// When a proxy CIDR is explicitly trusted, X-Forwarded-For from that proxy is honored.
	trusted := NewRouter(DependencyChecks{TrustedProxies: []string{"198.51.100.0/24"}})
	var trustedIP string
	trusted.GET("/test-client-ip", func(c *gin.Context) {
		trustedIP = c.ClientIP()
		c.Status(http.StatusOK)
	})
	req2 := httptest.NewRequest(http.MethodGet, "/test-client-ip", nil)
	req2.RemoteAddr = "198.51.100.10:12345"
	req2.Header.Set("X-Forwarded-For", "203.0.113.99")
	w2 := httptest.NewRecorder()
	trusted.ServeHTTP(w2, req2)
	if trustedIP != "203.0.113.99" {
		t.Fatalf("trusted ClientIP() = %q, want %q", trustedIP, "203.0.113.99")
	}
}

// TestAudit_MountWebRoutes_BlocksWebRootSourceExposure verifies that MountWebRoutes does not
// expose the entire web/ source directory (e.g. package.json, src/App.tsx) under /web.
func TestAudit_MountWebRoutes_BlocksWebRootSourceExposure(t *testing.T) {
	webDir := t.TempDir()
	for _, rel := range []struct {
		path    string
		content string
	}{
		{"package.json", `{"name":"secret-web"}`},
		{"src/App.tsx", "export const App = () => null;"},
		{"dist/index.html", "<html>SPA</html>"},
		{"legacy/index.html", "<html>LEGACY</html>"},
	} {
		full := filepath.Join(webDir, rel.path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(rel.content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}

	r := NewRouter(DependencyChecks{})
	MountWebRoutes(r, webDir)

	for _, blocked := range []string{"/web/package.json", "/web/src/App.tsx", "/web/src"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, blocked, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404 (body=%q)", blocked, w.Code, w.Body.String())
		}
	}

	wLegacy := httptest.NewRecorder()
	r.ServeHTTP(wLegacy, httptest.NewRequest(http.MethodGet, "/web/legacy/", nil))
	if wLegacy.Code != http.StatusOK || !strings.Contains(wLegacy.Body.String(), "LEGACY") {
		t.Errorf("GET /web/legacy/ status = %d body=%q, want 200 LEGACY", wLegacy.Code, wLegacy.Body.String())
	}

	wRoot := httptest.NewRecorder()
	r.ServeHTTP(wRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if wRoot.Code != http.StatusOK || !strings.Contains(wRoot.Body.String(), "SPA") {
		t.Errorf("GET / status = %d body=%q, want 200 SPA", wRoot.Code, wRoot.Body.String())
	}
}

// TestAudit_Readyz_DoesNotLeakInternalError verifies that /readyz returns a generic "unavailable"
// component status rather than exposing internal driver/network error details.
func TestAudit_Readyz_DoesNotLeakInternalError(t *testing.T) {
	r := NewRouter(DependencyChecks{
		CheckMySQL: func(context.Context) error {
			return errors.New("dial tcp 10.0.0.5:3306: access denied for user 'root'")
		},
		CheckRedis: func(context.Context) error {
			return errors.New("redis internal secret host 10.0.0.6:6379 refused")
		},
		CheckRabbitMQ: func() error {
			return errors.New("amqp internal credential failure on 10.0.0.7:5672")
		},
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz status = %d, want 503", w.Code)
	}
	body := w.Body.String()
	for _, secret := range []string{"10.0.0.5", "access denied", "10.0.0.6", "10.0.0.7", "credential"} {
		if strings.Contains(body, secret) {
			t.Errorf("GET /readyz leaked internal error detail %q in body: %s", secret, body)
		}
	}
	if !strings.Contains(body, `"mysql":"unavailable"`) ||
		!strings.Contains(body, `"redis":"unavailable"`) ||
		!strings.Contains(body, `"rabbitmq":"unavailable"`) {
		t.Errorf("GET /readyz expected unavailable statuses, got: %s", body)
	}
}
