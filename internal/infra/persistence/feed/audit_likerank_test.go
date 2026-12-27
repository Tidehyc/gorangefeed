package feed

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type auditLikeRankConnector struct {
	mu      sync.Mutex
	queries []string
}

func (c *auditLikeRankConnector) Connect(context.Context) (driver.Conn, error) {
	return &auditLikeRankConn{parent: c}, nil
}
func (*auditLikeRankConnector) Driver() driver.Driver { return auditLikeRankDriver{} }

type auditLikeRankDriver struct{}

func (auditLikeRankDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

type auditLikeRankConn struct{ parent *auditLikeRankConnector }

func (*auditLikeRankConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*auditLikeRankConn) Close() error                        { return nil }
func (*auditLikeRankConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }

func (c *auditLikeRankConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.parent.mu.Lock()
	c.parent.queries = append(c.parent.queries, query)
	c.parent.mu.Unlock()
	return &auditLikeRankEmptyRows{}, nil
}

type auditLikeRankEmptyRows struct{}

func (*auditLikeRankEmptyRows) Columns() []string         { return []string{"video_id", "like_count"} }
func (*auditLikeRankEmptyRows) Close() error              { return nil }
func (*auditLikeRankEmptyRows) Next([]driver.Value) error { return io.EOF }

// TestAudit_ListLikeRankVideos_UsesVideoStatsVideoID verifies the WHERE cursor and ORDER BY use
// s.video_id (matching idx_like_rank on video_stats(like_count DESC, video_id DESC)) instead of v.id.
func TestAudit_ListLikeRankVideos_UsesVideoStatsVideoID(t *testing.T) {
	conn := &auditLikeRankConnector{}
	sqlDB := sql.OpenDB(conn)
	defer sqlDB.Close()

	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}

	repo := NewFeedDBRepository(db)
	if _, err := repo.ListLikeRankVideos(context.Background(), 100, 50, 10); err != nil {
		t.Fatalf("ListLikeRankVideos: %v", err)
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.queries) != 1 {
		t.Fatalf("expected 1 query, got %d", len(conn.queries))
	}
	q := conn.queries[0]
	if !strings.Contains(q, "s.video_id < ?") || !strings.Contains(q, "ORDER BY s.like_count DESC, s.video_id DESC") {
		t.Fatalf("ListLikeRankVideos SQL does not align with idx_like_rank (s.video_id): %s", q)
	}
}
