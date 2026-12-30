package playback

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainplayback "github.com/Tidehyc/gorangefeed/internal/domain/playback"
	serviceplayback "github.com/Tidehyc/gorangefeed/internal/service/playback"
	"github.com/gin-gonic/gin"
)

func TestAudit_ReportEvents_EnforcesBatchAndBodyLimits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := serviceplayback.NewService()
	h := NewHandler(svc)
	engine := gin.New()
	engine.POST("/api/v1/playback/events", h.ReportEvents)

	t.Run("rejects batch over 100 events", func(t *testing.T) {
		events := make([]*domainplayback.PlaybackQualityEvent, 101)
		for i := range events {
			events[i] = &domainplayback.PlaybackQualityEvent{VideoID: 1, FirstFrameMs: 100, NetworkType: "wifi"}
		}
		raw, _ := json.Marshal(ReportEventsRequest{Events: events})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/playback/events", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
		}
	})

	t.Run("rejects body over 1 MiB", func(t *testing.T) {
		padding := strings.Repeat("x", (1<<20)+1024)
		raw := []byte(`{"video_id":1,"error_code":"` + padding + `"}`)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/playback/events", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 for oversized body", w.Code)
		}
	})

	t.Run("skips out-of-range event metrics", func(t *testing.T) {
		raw, _ := json.Marshal(ReportEventsRequest{
			Events: []*domainplayback.PlaybackQualityEvent{
				{VideoID: 1, FirstFrameMs: 999_999, NetworkType: "wifi"},
			},
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/playback/events", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
		}
		var resp struct {
			Data struct {
				ProcessedCount int `json:"processed_count"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if resp.Data.ProcessedCount != 0 {
			t.Fatalf("processed_count = %d, want 0 for out-of-range event", resp.Data.ProcessedCount)
		}
	})
}
