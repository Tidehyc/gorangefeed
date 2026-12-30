package account

import (
	"context"
	"testing"
	"time"

	"github.com/Tidehyc/gorangefeed/internal/infra/config"
	"github.com/Tidehyc/gorangefeed/internal/infra/jwt"
	"github.com/Tidehyc/gorangefeed/internal/infra/response"
)

// TestAudit_RefreshToken_RejectedAfterChangePassword verifies that refresh tokens issued before
// ChangePassword are rejected and their sessions revoked, preventing indefinite credential bypass.
func TestAudit_RefreshToken_RejectedAfterChangePassword(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cfg := config.JWTConfig{
		AccessSecret:  "test_secret_for_access_123456",
		RefreshSecret: "test_secret_for_refresh_123456",
		AccessTTL:     15 * time.Minute,
		RefreshTTL:    7 * 24 * time.Hour,
	}
	jwtMgr := jwt.NewTokenManager(cfg)
	repo := newMockRepository()
	store := newMockTokenStore()
	svc := NewService(repo, store, jwtMgr, cfg)

	user, err := svc.Register(ctx, "audit_user", "Password123")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	pair, _, err := svc.Login(ctx, "audit_user", "Password123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	claims, err := jwtMgr.VerifyRefreshToken(pair.RefreshToken)
	if err != nil {
		t.Fatalf("VerifyRefreshToken: %v", err)
	}

	// Ensure JWT iat (second granularity) is strictly earlier than ChangePassword's invalidBefore.
	time.Sleep(1100 * time.Millisecond)

	if err := svc.ChangePassword(ctx, user.ID, "Password123", "NewPassword456"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}

	if _, err := svc.RefreshToken(ctx, pair.RefreshToken); err == nil {
		t.Fatal("RefreshToken succeeded after ChangePassword; old refresh token must be rejected")
	} else {
		assertAppCode(t, err, response.CodeUnauthorized)
	}

	if _, exists := store.sessions[claims.SessionID]; exists {
		t.Fatalf("expected session %q to be revoked after invalidated refresh attempt", claims.SessionID)
	}
}
