package video

import "errors"

var (
	ErrVideoNotFound           = errors.New("video not found")
	ErrVideoForbidden          = errors.New("forbidden: only video author can perform this operation")
	ErrInvalidAuthorID         = errors.New("invalid author id")
	ErrEmptyTitle              = errors.New("video title cannot be empty")
	ErrTitleTooLong            = errors.New("video title exceeds maximum length (128 characters)")
	ErrDescriptionTooLong      = errors.New("video description exceeds maximum length (1000 characters)")
	ErrEmptyPlayURL            = errors.New("video play_url cannot be empty")
	ErrPlayURLTooLong          = errors.New("video play_url exceeds maximum length (512 characters)")
	ErrCoverURLTooLong         = errors.New("video cover_url exceeds maximum length (512 characters)")
	ErrInvalidPlayURL          = errors.New("video play_url must start with /media/videos/ or an allowed https CDN prefix")
	ErrInvalidCoverURL         = errors.New("video cover_url must start with /media/covers/ or an allowed https CDN prefix")
	ErrIdempotencyKeyTooLong   = errors.New("idempotency_key exceeds maximum length (128 characters)")
	ErrDuplicateIdempotencyKey = errors.New("duplicate idempotency key for author")
	ErrInvalidCursor           = errors.New("invalid pagination cursor")
	ErrInvalidLimit            = errors.New("invalid pagination limit")
)
