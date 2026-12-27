package account

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tidehyc/gorangefeed/internal/infra/middleware"
	"github.com/Tidehyc/gorangefeed/internal/infra/storage"
	"github.com/gin-gonic/gin"
)

type auditOversizedReader struct {
	remaining int64
	readTotal int64
}

func (r *auditOversizedReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > r.remaining {
		n = int(r.remaining)
	}
	for i := 0; i < n; i++ {
		p[i] = 'a'
	}
	r.remaining -= int64(n)
	r.readTotal += int64(n)
	return n, nil
}

// TestAudit_UploadAvatar_EnforcesMaxBytesReader verifies that UploadAvatar wraps the request body
// with http.MaxBytesReader instead of allowing unbounded multipart streaming.
func TestAudit_UploadAvatar_EnforcesMaxBytesReader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	avatarStore, err := storage.NewAvatarStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewAvatarStorage: %v", err)
	}
	h := NewHandler(nil, nil, avatarStore)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextKeyUserID, int64(1))
		c.Next()
	})
	r.POST("/api/v1/users/avatar", h.UploadAvatar)

	reader := &auditOversizedReader{remaining: int64(storage.MaxAvatarSize) + (10 << 20)}
	body := io.MultiReader(bytes.NewReader([]byte("--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.png\"\r\nContent-Type: image/png\r\n\r\n")), reader)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/users/avatar", body)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	maxAllowed := int64(storage.MaxAvatarSize) + (2 << 20)
	if reader.readTotal > maxAllowed {
		t.Fatalf("UploadAvatar read %d bytes without MaxBytesReader cap (maxAllowed=%d)", reader.readTotal, maxAllowed)
	}
}
