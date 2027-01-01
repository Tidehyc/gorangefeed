package admin_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainmoderation "github.com/Tidehyc/gorangefeed/internal/domain/moderation"
)

func TestAudit_M8_HandlerUsesErrorsIs(t *testing.T) {
	t.Run("wrapped ErrTaskAlreadyProcessed on takedown returns 409", func(t *testing.T) {
		svc := &mockModerationService{
			takedownFn: func(context.Context, int64, int64, string) error {
				return fmt.Errorf("state check: %w", domainmoderation.ErrTaskAlreadyProcessed)
			},
		}
		router, token := setupAdminRouter(svc)

		req, _ := http.NewRequest(http.MethodPost, "/api/v1/admin/videos/202/takedown", bytes.NewReader([]byte(`{"reason":"policy"}`)))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusConflict {
			t.Fatalf("expected 409 Conflict for wrapped ErrTaskAlreadyProcessed, got %d: %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "already taken down") {
			t.Fatalf("expected accurate 409 message for non-takedown terminal states, got %s", w.Body.String())
		}
	})

	t.Run("wrapped ErrTaskNotFound on review returns 404", func(t *testing.T) {
		svc := &mockModerationService{
			reviewFn: func(context.Context, int64, int64, string, string) error {
				return fmt.Errorf("load task: %w", domainmoderation.ErrTaskNotFound)
			},
		}
		router, token := setupAdminRouter(svc)

		req, _ := http.NewRequest(http.MethodPost, "/api/v1/admin/videos/202/review", bytes.NewReader([]byte(`{"action":"approve"}`)))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusNotFound {
			t.Fatalf("expected 404 Not Found for wrapped ErrTaskNotFound, got %d: %s", w.Code, w.Body.String())
		}
	})
}
