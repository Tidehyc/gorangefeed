package account

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	domainaccount "github.com/Tidehyc/gorangefeed/internal/domain/account"
	"github.com/Tidehyc/gorangefeed/internal/infra/jwt"
	"github.com/Tidehyc/gorangefeed/internal/infra/middleware"
	"github.com/Tidehyc/gorangefeed/internal/infra/response"
	"github.com/Tidehyc/gorangefeed/internal/infra/storage"
	serviceaccount "github.com/Tidehyc/gorangefeed/internal/service/account"
	"github.com/gin-gonic/gin"
)

// Handler handles HTTP requests for the account domain.
type Handler struct {
	svc           serviceaccount.Service
	jwtMgr        *jwt.TokenManager
	avatarStorage *storage.AvatarStorage
}

// NewHandler creates a new account Handler.
func NewHandler(svc serviceaccount.Service, jwtMgr *jwt.TokenManager, avatarStorage *storage.AvatarStorage) *Handler {
	return &Handler{
		svc:           svc,
		jwtMgr:        jwtMgr,
		avatarStorage: avatarStorage,
	}
}

// Register handles POST /api/v1/auth/register.
func (h *Handler) Register(c *gin.Context) {
	var req RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, response.ErrInvalidParam("Invalid request format"))
		return
	}

	username := strings.TrimSpace(req.Username)
	password := req.Password
	if username == "" || password == "" {
		response.Fail(c, response.ErrInvalidParam("Username and password are required"))
		return
	}

	user, err := h.svc.Register(c.Request.Context(), username, password)
	if err != nil {
		response.Fail(c, err)
		return
	}

	// A freshly registered account has no relations and no works, so the counters are known to
	// be zero without a round trip.
	response.Success(c, http.StatusCreated, ToUserProfileResponse(user, domainaccount.ProfileStats{}))
}

// Login handles POST /api/v1/auth/login.
func (h *Handler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, response.ErrInvalidParam("Invalid request format"))
		return
	}

	username := strings.TrimSpace(req.Username)
	password := req.Password
	if username == "" || password == "" {
		response.Fail(c, response.ErrInvalidParam("Username and password are required"))
		return
	}

	tokens, user, err := h.svc.Login(c.Request.Context(), username, password)
	if err != nil {
		response.Fail(c, err)
		return
	}

	response.OK(c, LoginResponse{
		Tokens: *tokens,
		User:   h.toProfileResponse(c.Request.Context(), user),
	})
}

// RefreshToken handles POST /api/v1/auth/refresh.
func (h *Handler) RefreshToken(c *gin.Context) {
	var req RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, response.ErrInvalidParam("Invalid request format"))
		return
	}

	refreshToken := strings.TrimSpace(req.RefreshToken)
	if refreshToken == "" {
		response.Fail(c, response.ErrInvalidParam("refresh_token is required"))
		return
	}

	tokens, err := h.svc.RefreshToken(c.Request.Context(), refreshToken)
	if err != nil {
		response.Fail(c, err)
		return
	}

	response.OK(c, tokens)
}

// Logout handles POST /api/v1/auth/logout.
func (h *Handler) Logout(c *gin.Context) {
	var req LogoutRequest
	_ = c.ShouldBindJSON(&req)

	sessionID := ""
	if req.RefreshToken != "" {
		claims, err := h.jwtMgr.VerifyRefreshToken(req.RefreshToken)
		if err == nil && claims != nil {
			sessionID = claims.SessionID
		}
	}

	accessToken := middleware.ExtractToken(c)
	_ = h.svc.Logout(c.Request.Context(), sessionID, accessToken)

	response.OK(c, gin.H{"message": "Logged out successfully"})
}

// GetMe handles GET /api/v1/users/me (requires JWTAuth).
func (h *Handler) GetMe(c *gin.Context) {
	userID := middleware.MustGetUserID(c)

	user, err := h.svc.GetProfile(c.Request.Context(), userID)
	if err != nil {
		response.Fail(c, err)
		return
	}

	response.OK(c, h.toProfileResponse(c.Request.Context(), user))
}

// toProfileResponse attaches the aggregated counters to a profile payload. Stats failures are
// already degraded to zeroes by the service, so this cannot turn a successful profile read into
// an error response.
func (h *Handler) toProfileResponse(ctx context.Context, user *domainaccount.User) UserProfileResponse {
	stats, _ := h.svc.GetProfileStats(ctx, user.ID)
	return ToUserProfileResponse(user, stats)
}

// UpdateMe handles PUT /api/v1/users/me (requires JWTAuth).
func (h *Handler) UpdateMe(c *gin.Context) {
	userID := middleware.MustGetUserID(c)

	var req UpdateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, response.ErrInvalidParam("Invalid request format"))
		return
	}

	nickname := strings.TrimSpace(req.Nickname)
	bio := strings.TrimSpace(req.Bio)
	if nickname == "" && bio == "" {
		response.Fail(c, response.ErrInvalidParam("At least nickname or bio must be provided"))
		return
	}

	user, err := h.svc.UpdateProfile(c.Request.Context(), userID, nickname, bio)
	if err != nil {
		response.Fail(c, err)
		return
	}

	response.OK(c, h.toProfileResponse(c.Request.Context(), user))
}

// ChangePassword handles PUT /api/v1/users/me/password (requires JWTAuth).
// Every token issued before the change stops working, including the caller's own, so the client
// is expected to sign in again with the new password.
func (h *Handler) ChangePassword(c *gin.Context) {
	userID := middleware.MustGetUserID(c)

	var req ChangePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, response.ErrInvalidParam("Invalid request format"))
		return
	}

	if req.OldPassword == "" || req.NewPassword == "" {
		response.Fail(c, response.ErrInvalidParam("old_password and new_password are required"))
		return
	}

	if err := h.svc.ChangePassword(c.Request.Context(), userID, req.OldPassword, req.NewPassword); err != nil {
		response.Fail(c, err)
		return
	}

	response.OK(c, gin.H{"message": "Password updated, please sign in again"})
}

// DeleteAccount handles DELETE /api/v1/users/me (requires JWTAuth).
func (h *Handler) DeleteAccount(c *gin.Context) {
	userID := middleware.MustGetUserID(c)

	var req DeleteAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, response.ErrInvalidParam("Invalid request format"))
		return
	}

	if req.Password == "" {
		response.Fail(c, response.ErrInvalidParam("password is required"))
		return
	}

	if err := h.svc.DeleteAccount(c.Request.Context(), userID, req.Password); err != nil {
		response.Fail(c, err)
		return
	}

	response.OK(c, gin.H{"message": "Account deleted"})
}

// UploadAvatar handles POST /api/v1/users/avatar (requires JWTAuth).
func (h *Handler) UploadAvatar(c *gin.Context) {
	userID := middleware.MustGetUserID(c)

	if h.avatarStorage == nil {
		response.Fail(c, response.ErrInternal("Avatar storage not configured"))
		return
	}

	// Bound multipart body before FormFile triggers ParseMultipartForm buffering.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, storage.MaxAvatarSize+(1<<20))

	fileHeader, err := c.FormFile("file")
	if err != nil {
		response.Fail(c, response.ErrInvalidParam("Missing avatar file in 'file' form-data field"))
		return
	}

	avatarURL, err := h.avatarStorage.SaveAvatar(userID, fileHeader)
	if err != nil {
		response.Fail(c, err)
		return
	}

	if err := h.svc.UpdateAvatar(c.Request.Context(), userID, avatarURL); err != nil {
		response.Fail(c, err)
		return
	}

	response.OK(c, gin.H{"avatar_url": avatarURL})
}

// GetPublicProfile handles GET /api/v1/users/:userId (soft auth).
func (h *Handler) GetPublicProfile(c *gin.Context) {
	rawID := c.Param("userId")
	targetID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || targetID <= 0 {
		response.Fail(c, response.ErrInvalidParam("Invalid userId"))
		return
	}

	user, err := h.svc.GetProfile(c.Request.Context(), targetID)
	if err != nil {
		response.Fail(c, err)
		return
	}

	if user.Status != domainaccount.UserStatusActive {
		response.Fail(c, response.ErrNotFound("User not found"))
		return
	}

	stats, _ := h.svc.GetProfileStats(c.Request.Context(), user.ID)
	response.OK(c, ToPublicUserProfileResponse(user, stats))
}
