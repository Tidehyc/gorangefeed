package admin_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainmoderation "github.com/Tidehyc/gorangefeed/internal/domain/moderation"
)

func TestAudit_AdminHandler_DoesNotLeakInternalError(t *testing.T) {
	secretErr := errors.New("mysql: Table 'gorangefeed.secret_tbl' doesn't exist")
	svc := &mockModerationService{
		listFn: func(context.Context, domainmoderation.ReviewStatus, int64, int) ([]*domainmoderation.ReviewTask, int64, bool, error) {
			return nil, 0, false, secretErr
		},
		reviewFn: func(context.Context, int64, int64, string, string) error {
			return secretErr
		},
		takedownFn: func(context.Context, int64, int64, string) error {
			return secretErr
		},
		banUserFn: func(context.Context, int64, int64, string) (bool, error) {
			return false, secretErr
		},
		unbanFn: func(context.Context, int64, int64, string) error {
			return secretErr
		},
	}

	engine, token := setupAdminRouter(svc)

	requests := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/admin/reviews", ""},
		{http.MethodPost, "/api/v1/admin/videos/1/review", `{"action":"approve"}`},
		{http.MethodPost, "/api/v1/admin/videos/1/takedown", `{"reason":"policy"}`},
		{http.MethodPost, "/api/v1/admin/users/2/ban", `{"reason":"abuse"}`},
		{http.MethodPost, "/api/v1/admin/users/2/unban", `{}`},
	}

	for _, tc := range requests {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)

			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500 (body=%s)", w.Code, w.Body.String())
			}
			body := w.Body.String()
			if strings.Contains(body, "secret_tbl") || strings.Contains(body, "mysql") {
				t.Fatalf("response leaked internal error: %s", body)
			}
		})
	}
}
