package middleware

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domainaccount "github.com/Tidehyc/gorangefeed/internal/domain/account"
	"github.com/Tidehyc/gorangefeed/internal/infra/config"
	"github.com/Tidehyc/gorangefeed/internal/infra/jwt"
	"github.com/gin-gonic/gin"
)

type stubAuditRoleResolver struct {
	user *domainaccount.User
	err  error
}

func (s *stubAuditRoleResolver) FindByID(context.Context, int64) (*domainaccount.User, error) {
	return s.user, s.err
}

// TestAudit_AccessLog_RedactsSensitiveQueryAndNoPanicWithoutRequestID ensures sensitive query
// parameters (ticket, token) are redacted before logging and missing request_id does not panic.
func TestAudit_AccessLog_RedactsSensitiveQueryAndNoPanicWithoutRequestID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	r := gin.New()
	// Intentionally omit RequestID() middleware to verify no unchecked type-assertion panic.
	r.Use(AccessLog(logger))
	r.GET("/api/v1/notifications/stream", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/stream?ticket=super-secret-ticket&token=eyJ.secret.jwt&page=2", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	logged := buf.String()
	if strings.Contains(logged, "super-secret-ticket") || strings.Contains(logged, "eyJ.secret.jwt") {
		t.Fatalf("AccessLog leaked sensitive query param in plaintext: %s", logged)
	}
	if !strings.Contains(logged, "REDACTED") {
		t.Fatalf("expected REDACTED placeholder in AccessLog: %s", logged)
	}
	if !strings.Contains(logged, "page=2") {
		t.Fatalf("expected non-sensitive query param page=2 to remain in AccessLog: %s", logged)
	}
}

// TestAudit_RequireRole_RejectsSuspendedAndDeletedAdmin ensures suspended/deleted admins are
// denied even if Redis ban checks fail open.
func TestAudit_RequireRole_RejectsSuspendedAndDeletedAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	jwtMgr := jwt.NewTokenManager(config.JWTConfig{
		AccessSecret: "test_access_secret_1234567890",
		AccessTTL:    time.Hour,
	})
	_ = jwtMgr

	for _, status := range []domainaccount.UserStatus{
		domainaccount.UserStatusSuspended,
		domainaccount.UserStatusDeleted,
	} {
		t.Run(string(status), func(t *testing.T) {
			resolver := &stubAuditRoleResolver{
				user: &domainaccount.User{ID: 1, Role: domainaccount.RoleAdmin, Status: status},
			}
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set(ContextKeyUserID, int64(1))
				c.Next()
			})
			r.GET("/admin", RequireRole(resolver, domainaccount.RoleAdmin), func(c *gin.Context) {
				c.Status(http.StatusOK)
			})

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin", nil))
			if w.Code != http.StatusForbidden {
				t.Fatalf("status=%s: got HTTP %d, want 403", status, w.Code)
			}
		})
	}
}
