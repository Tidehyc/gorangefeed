package account

import (
	"context"
	"errors"
	"fmt"
	"time"

	domainaccount "github.com/Tidehyc/gorangefeed/internal/domain/account"
	"github.com/Tidehyc/gorangefeed/internal/infra/config"
	"github.com/Tidehyc/gorangefeed/internal/infra/jwt"
	"github.com/Tidehyc/gorangefeed/internal/infra/response"
	"github.com/google/uuid"
)

// TokenPair represents the access and refresh token returned to client.
type TokenPair struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	TokenType    string `json:"token_type"`
}

// Service defines application-level use cases for accounts.
type Service interface {
	Register(ctx context.Context, username, password string) (*domainaccount.User, error)
	Login(ctx context.Context, username, password string) (*TokenPair, *domainaccount.User, error)
	RefreshToken(ctx context.Context, refreshTokenStr string) (*TokenPair, error)
	Logout(ctx context.Context, sessionID, accessTokenStr string) error
	GetProfile(ctx context.Context, userID int64) (*domainaccount.User, error)
	UpdateProfile(ctx context.Context, userID int64, nickname, bio string) (*domainaccount.User, error)
	UpdateAvatar(ctx context.Context, userID int64, avatarURL string) error
	// ChangePassword verifies the current credential, stores a new hash and retires every token
	// issued before the change so other devices cannot keep using the old session.
	ChangePassword(ctx context.Context, userID int64, oldPassword, newPassword string) error
	// DeleteAccount soft-deletes the account: the author's videos are hidden first, then the
	// account status becomes deleted and all issued tokens are retired.
	DeleteAccount(ctx context.Context, userID int64, password string) error
	// GetProfileStats aggregates the counters rendered on a profile page. A service without a
	// stats provider returns a zeroed block rather than failing the profile request.
	GetProfileStats(ctx context.Context, userID int64) (domainaccount.ProfileStats, error)
}

// Option customises a service instance without widening the constructor signature for every
// caller that does not need the dependency.
type Option func(*service)

// WithVideoHider injects the content dependency used by DeleteAccount.
func WithVideoHider(hider domainaccount.VideoHider) Option {
	return func(s *service) {
		s.videoHider = hider
	}
}

// WithProfileStats injects the read model that aggregates following/follower/work/like counters.
// Without it every profile reports zero, which is the pre-M14 behaviour.
func WithProfileStats(provider domainaccount.ProfileStatsProvider) Option {
	return func(s *service) {
		s.profileStats = provider
	}
}

type service struct {
	repo         domainaccount.Repository
	tokenStore   domainaccount.TokenStore
	jwtManager   *jwt.TokenManager
	cfg          config.JWTConfig
	videoHider   domainaccount.VideoHider
	profileStats domainaccount.ProfileStatsProvider
}

// NewService creates a new account application Service.
func NewService(repo domainaccount.Repository, tokenStore domainaccount.TokenStore, jwtManager *jwt.TokenManager, cfg config.JWTConfig, opts ...Option) Service {
	s := &service{
		repo:       repo,
		tokenStore: tokenStore,
		jwtManager: jwtManager,
		cfg:        cfg,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *service) Register(ctx context.Context, username, password string) (*domainaccount.User, error) {
	if err := domainaccount.ValidateUsername(username); err != nil {
		return nil, response.ErrInvalidParam(err.Error())
	}
	if err := domainaccount.ValidatePassword(password); err != nil {
		return nil, response.ErrInvalidParam(err.Error())
	}

	hash, err := domainaccount.HashPassword(password)
	if err != nil {
		return nil, fmt.Errorf("hash password failed: %w", err)
	}

	user := &domainaccount.User{
		Username:     username,
		PasswordHash: hash,
		Nickname:     username,
		Status:       domainaccount.UserStatusActive,
		Role:         domainaccount.RoleUser,
	}

	if err := s.repo.Create(ctx, user); err != nil {
		if errors.Is(err, domainaccount.ErrUsernameTaken) {
			return nil, response.ErrConflict("Username is already taken")
		}
		return nil, err
	}

	return user, nil
}

func (s *service) Login(ctx context.Context, username, password string) (*TokenPair, *domainaccount.User, error) {
	user, err := s.repo.FindByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return nil, nil, response.ErrUnauthorized("Invalid username or password")
		}
		return nil, nil, err
	}

	if user.Status != domainaccount.UserStatusActive {
		return nil, nil, response.ErrForbidden("User account is inactive or suspended")
	}

	if !domainaccount.CheckPassword(password, user.PasswordHash) {
		return nil, nil, response.ErrUnauthorized("Invalid username or password")
	}

	sessionID := uuid.NewString()
	accTokenID := uuid.NewString()
	refTokenID := uuid.NewString()

	accessToken, _, err := s.jwtManager.GenerateAccessToken(user.ID, accTokenID)
	if err != nil {
		return nil, nil, fmt.Errorf("generate access token: %w", err)
	}

	refreshToken, _, err := s.jwtManager.GenerateRefreshToken(user.ID, sessionID, refTokenID)
	if err != nil {
		return nil, nil, fmt.Errorf("generate refresh token: %w", err)
	}

	if err := s.tokenStore.CreateSession(ctx, sessionID, refTokenID, s.cfg.RefreshTTL); err != nil {
		return nil, nil, fmt.Errorf("create session in token store: %w", err)
	}

	pair := &TokenPair{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    int64(s.cfg.AccessTTL.Seconds()),
		TokenType:    "Bearer",
	}

	return pair, user, nil
}

func (s *service) RefreshToken(ctx context.Context, refreshTokenStr string) (*TokenPair, error) {
	refClaims, err := s.jwtManager.VerifyRefreshToken(refreshTokenStr)
	if err != nil {
		return nil, response.ErrUnauthorized("Invalid or expired refresh token")
	}

	// Suspension must terminate the refresh chain, otherwise a banned account can keep minting
	// access tokens forever while its access tokens are being rejected one by one.
	user, err := s.repo.FindByID(ctx, refClaims.UserID)
	if err != nil || user.Status != domainaccount.UserStatusActive {
		_ = s.tokenStore.RevokeSession(ctx, refClaims.SessionID)
		return nil, response.ErrUnauthorized("User account is inactive or suspended")
	}

	// Enforce credential invalidation cutoffs (e.g. after ChangePassword or DeleteAccount) on
	// refresh tokens too; otherwise a compromised refresh token keeps minting fresh access tokens.
	var issuedAt time.Time
	if refClaims.IssuedAt != nil {
		issuedAt = refClaims.IssuedAt.Time
	}
	if invalidated, err := s.tokenStore.IsUserTokenInvalidated(ctx, refClaims.UserID, issuedAt); err == nil && invalidated {
		_ = s.tokenStore.RevokeSession(ctx, refClaims.SessionID)
		return nil, response.ErrUnauthorized("Refresh token invalidated by credential change")
	}

	newTokenID := uuid.NewString()
	rotationResult, err := s.tokenStore.RotateSession(ctx, refClaims.SessionID, refClaims.TokenID, newTokenID, s.cfg.RefreshTTL)
	if err != nil {
		return nil, fmt.Errorf("rotate token session: %w", err)
	}

	switch rotationResult {
	case domainaccount.RotationSessionNotFound:
		return nil, response.ErrUnauthorized("Session expired or already logged out")
	case domainaccount.RotationReplayDetected:
		return nil, response.ErrUnauthorized("Security violation: Token replay detected. Session terminated.")
	case domainaccount.RotationOK:
		// Succeeded
	default:
		return nil, response.ErrUnauthorized("Unable to validate token rotation")
	}

	newAccTokenID := uuid.NewString()
	newAccessToken, _, err := s.jwtManager.GenerateAccessToken(refClaims.UserID, newAccTokenID)
	if err != nil {
		return nil, fmt.Errorf("generate new access token: %w", err)
	}

	newRefreshToken, _, err := s.jwtManager.GenerateRefreshToken(refClaims.UserID, refClaims.SessionID, newTokenID)
	if err != nil {
		return nil, fmt.Errorf("generate new refresh token: %w", err)
	}

	return &TokenPair{
		AccessToken:  newAccessToken,
		RefreshToken: newRefreshToken,
		ExpiresIn:    int64(s.cfg.AccessTTL.Seconds()),
		TokenType:    "Bearer",
	}, nil
}

func (s *service) Logout(ctx context.Context, sessionID, accessTokenStr string) error {
	if sessionID != "" {
		_ = s.tokenStore.RevokeSession(ctx, sessionID)
	}

	if accessTokenStr != "" {
		claims, err := s.jwtManager.VerifyAccessToken(accessTokenStr)
		if err == nil && claims != nil {
			remaining := time.Until(claims.ExpiresAt.Time)
			if remaining > 0 {
				_ = s.tokenStore.BlacklistAccessToken(ctx, claims.TokenID, remaining)
			}
		}
	}

	return nil
}

func (s *service) GetProfile(ctx context.Context, userID int64) (*domainaccount.User, error) {
	user, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return nil, response.ErrNotFound("User not found")
		}
		return nil, err
	}
	return user, nil
}

// GetProfileStats returns the profile counters. Aggregation failures degrade to zeros on
// purpose: a profile page must still render its avatar, nickname and settings entry when the
// stats read model is unavailable.
func (s *service) GetProfileStats(ctx context.Context, userID int64) (domainaccount.ProfileStats, error) {
	if s.profileStats == nil {
		return domainaccount.ProfileStats{}, nil
	}
	stats, err := s.profileStats.GetProfileStats(ctx, userID)
	if err != nil {
		return domainaccount.ProfileStats{}, nil
	}
	return stats, nil
}

func (s *service) UpdateProfile(ctx context.Context, userID int64, nickname, bio string) (*domainaccount.User, error) {
	if len(nickname) > 64 {
		return nil, response.ErrInvalidParam("Nickname length cannot exceed 64 characters")
	}
	if len(bio) > 255 {
		return nil, response.ErrInvalidParam("Bio length cannot exceed 255 characters")
	}

	if err := s.repo.UpdateProfile(ctx, userID, nickname, bio); err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return nil, response.ErrNotFound("User not found")
		}
		return nil, err
	}

	return s.repo.FindByID(ctx, userID)
}

func (s *service) UpdateAvatar(ctx context.Context, userID int64, avatarURL string) error {
	if err := s.repo.UpdateAvatar(ctx, userID, avatarURL); err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return response.ErrNotFound("User not found")
		}
		return err
	}
	return nil
}

func (s *service) ChangePassword(ctx context.Context, userID int64, oldPassword, newPassword string) error {
	user, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return response.ErrNotFound("User not found")
		}
		return err
	}

	if !domainaccount.CheckPassword(oldPassword, user.PasswordHash) {
		return response.ErrUnauthorized("Current password is incorrect")
	}
	if oldPassword == newPassword {
		return response.ErrInvalidParam("New password must differ from the current password")
	}
	if err := domainaccount.ValidatePassword(newPassword); err != nil {
		return response.ErrInvalidParam(err.Error())
	}

	hash, err := domainaccount.HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash password failed: %w", err)
	}

	if err := s.repo.UpdatePassword(ctx, userID, hash); err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return response.ErrNotFound("User not found")
		}
		return err
	}

	s.retireCredentials(ctx, userID)
	return nil
}

func (s *service) DeleteAccount(ctx context.Context, userID int64, password string) error {
	user, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return response.ErrNotFound("User not found")
		}
		return err
	}

	if !domainaccount.CheckPassword(password, user.PasswordHash) {
		return response.ErrUnauthorized("Password is incorrect")
	}

	// Hide the content before flipping the status. If hiding fails the account stays usable and
	// the caller can retry, rather than ending up with a deleted account whose videos still sit
	// in every timeline.
	if s.videoHider != nil {
		if _, err := s.videoHider.HideAllByAuthor(ctx, userID); err != nil {
			return fmt.Errorf("hide author videos failed: %w", err)
		}
	}

	// Anonymise before marking the account deleted: comment threads and mention records keep
	// pointing at this row, and they render whatever nickname and handle it still carries.
	if err := s.repo.Anonymize(ctx, userID); err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return response.ErrNotFound("User not found")
		}
		return fmt.Errorf("anonymize account failed: %w", err)
	}

	if err := s.repo.UpdateStatus(ctx, userID, domainaccount.UserStatusDeleted); err != nil {
		if errors.Is(err, domainaccount.ErrUserNotFound) {
			return response.ErrNotFound("User not found")
		}
		return err
	}

	s.retireCredentials(ctx, userID)
	return nil
}

// retireCredentials rejects every access token minted before now. Best effort on purpose: the
// credential change is already durable in MySQL, so surfacing a Redis failure here would tell the
// client the change failed and make it retry with the password it just replaced. A failed cutoff
// only leaves other devices holding their current access token until it expires.
func (s *service) retireCredentials(ctx context.Context, userID int64) {
	ttl := s.cfg.AccessTTL + s.cfg.RefreshTTL
	_ = s.tokenStore.InvalidateUserTokens(ctx, userID, time.Now(), ttl)
}
