package notification_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	domainnotification "github.com/Tidehyc/gorangefeed/internal/domain/notification"
	httpnotification "github.com/Tidehyc/gorangefeed/internal/http/notification"
	"github.com/Tidehyc/gorangefeed/internal/infra/middleware"
	servicenotification "github.com/Tidehyc/gorangefeed/internal/service/notification"
	"github.com/gin-gonic/gin"
)

type failingSSEWriter struct {
	header http.Header
	status int
}

func (w *failingSSEWriter) Header() http.Header         { return w.header }
func (w *failingSSEWriter) WriteHeader(code int)        { w.status = code }
func (w *failingSSEWriter) Write([]byte) (int, error)   { return 0, errors.New("broken pipe") }
func (w *failingSSEWriter) Flush()                      {}

// TestAudit_SSEStream_ExitsOnWriteError verifies that Stream returns promptly when the underlying
// connection write fails instead of swallowing errors and hanging subscribed until client close.
func TestAudit_SSEStream_ExitsOnWriteError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hub := newMockHub()
	h := httpnotification.NewHandler(&mockService{}, hub)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextKeyUserID, int64(42))
		c.Next()
	})
	r.GET("/api/v1/notifications/stream", h.Stream)

	w := &failingSSEWriter{header: make(http.Header)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/stream", nil)
		r.ServeHTTP(w, req)
	}()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Stream did not exit after write error")
	}
}

type orderedMockHub struct {
	mu     sync.Mutex
	events []string
	ch     chan *servicenotification.SSEMessage
}

func (m *orderedMockHub) CreateTicket(context.Context, int64) (string, int, error) {
	return "t", 60, nil
}
func (m *orderedMockHub) ConsumeTicket(context.Context, string) (int64, error) {
	return 42, nil
}
func (m *orderedMockHub) Register(int64) chan *servicenotification.SSEMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, "register")
	m.ch = make(chan *servicenotification.SSEMessage, 4)
	return m.ch
}
func (m *orderedMockHub) Unregister(int64, chan *servicenotification.SSEMessage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ch != nil {
		close(m.ch)
		m.ch = nil
	}
}
func (m *orderedMockHub) GetCatchUpNotifications(context.Context, int64, string) ([]*domainnotification.Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, "catchup")
	return nil, nil
}

// TestAudit_SSEStream_RegistersBeforeCatchUp verifies Register happens before catch-up DB query
// so notifications published during catch-up are not dropped.
func TestAudit_SSEStream_RegistersBeforeCatchUp(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hub := &orderedMockHub{}
	h := httpnotification.NewHandler(&mockService{}, hub)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextKeyUserID, int64(42))
		c.Next()
	})
	r.GET("/api/v1/notifications/stream", h.Stream)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/stream?last_event_id=1-1", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	r.ServeHTTP(w, req)

	hub.mu.Lock()
	defer hub.mu.Unlock()
	if len(hub.events) < 2 || hub.events[0] != "register" || hub.events[1] != "catchup" {
		t.Fatalf("SSE lifecycle order = %v, want [register catchup]", hub.events)
	}
}
