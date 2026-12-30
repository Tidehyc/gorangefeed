package upload_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	domainupload "github.com/Tidehyc/gorangefeed/internal/domain/upload"
	httpupload "github.com/Tidehyc/gorangefeed/internal/http/upload"
	"github.com/gin-gonic/gin"
)

type countingErrorReader struct {
	remaining int64
	readTotal int64
}

func (r *countingErrorReader) Read(p []byte) (int, error) {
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

// TestAudit_UploadChunk_EnforcesMaxBytesReader verifies that UploadChunk wraps the request body
// with http.MaxBytesReader so oversized multipart uploads cannot stream unbounded data to disk.
func TestAudit_UploadChunk_EnforcesMaxBytesReader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &mockUploadService{
		uploadFn: func(context.Context, int64, string, int, string, io.Reader) error {
			return nil
		},
	}
	h := httpupload.NewHandler(svc)
	wantDefault := int64(domainupload.MaxFileSize) + (1 << 20)
	if got := h.MaxChunkBodyBytes(); got != wantDefault {
		t.Fatalf("expected default MaxChunkBodyBytes=%d, got %d", wantDefault, got)
	}

	const testLimit = int64(1 << 20)
	h.WithMaxChunkBodyBytes(testLimit)

	reader := &countingErrorReader{remaining: testLimit + (1 << 20)}
	var capturedMaxBytes bool

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_id", int64(1))
		c.Next()
		_, capturedMaxBytes = c.Request.Body.(interface{ Close() error })
	})
	_ = capturedMaxBytes
	r.POST("/api/v1/videos/chunk/upload", h.UploadChunk)

	body := io.MultiReader(bytes.NewReader([]byte("--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.bin\"\r\nContent-Type: application/octet-stream\r\n\r\n")), reader)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/videos/chunk/upload", body)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	maxAllowed := testLimit + (64 << 10)
	if reader.readTotal > maxAllowed {
		t.Fatalf("UploadChunk read %d bytes without MaxBytesReader cap (maxAllowed=%d)", reader.readTotal, maxAllowed)
	}
}
