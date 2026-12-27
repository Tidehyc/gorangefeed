package creator

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	domaincreator "github.com/Tidehyc/gorangefeed/internal/domain/creator"
	domainvideo "github.com/Tidehyc/gorangefeed/internal/domain/video"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type auditLockConnector struct {
	mu      sync.Mutex
	queries []string
}

func (c *auditLockConnector) Connect(context.Context) (driver.Conn, error) {
	return &auditLockConn{parent: c}, nil
}
func (*auditLockConnector) Driver() driver.Driver { return auditLockDriver{} }

type auditLockDriver struct{}

func (auditLockDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

type auditLockConn struct{ parent *auditLockConnector }

func (*auditLockConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*auditLockConn) Close() error                        { return nil }
func (*auditLockConn) Begin() (driver.Tx, error)           { return &auditLockTx{}, nil }
func (*auditLockConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &auditLockTx{}, nil
}

func (c *auditLockConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.parent.mu.Lock()
	c.parent.queries = append(c.parent.queries, query)
	c.parent.mu.Unlock()
	return &auditLockEmptyRows{}, nil
}

func (c *auditLockConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.parent.mu.Lock()
	c.parent.queries = append(c.parent.queries, query)
	c.parent.mu.Unlock()
	return driver.RowsAffected(1), nil
}

type auditLockTx struct{}

func (*auditLockTx) Commit() error   { return nil }
func (*auditLockTx) Rollback() error { return nil }

type auditLockEmptyRows struct{}

func (*auditLockEmptyRows) Columns() []string         { return []string{"id"} }
func (*auditLockEmptyRows) Close() error              { return nil }
func (*auditLockEmptyRows) Next([]driver.Value) error { return io.EOF }

func openAuditLockDB(t *testing.T) (*gorm.DB, *auditLockConnector) {
	t.Helper()
	conn := &auditLockConnector{}
	sqlDB := sql.OpenDB(conn)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	return db, conn
}

// TestAudit_CreatorRepositories_EmitForUpdateClause verifies that PublishDraft and Cancel actually
// emit SQL FOR UPDATE in GORM v2 (instead of the silently ignored v1 gorm:query_option).
func TestAudit_CreatorRepositories_EmitForUpdateClause(t *testing.T) {
	db, conn := openAuditLockDB(t)

	draftRepo := NewDraftRepository(db)
	_, _ = draftRepo.PublishDraft(context.Background(), 1, 1, func(context.Context, *domaincreator.Draft) (*domainvideo.Video, error) {
		return nil, nil
	})

	taskRepo := NewScheduledTaskRepository(db)
	_ = taskRepo.Cancel(context.Background(), "task-1", 1)

	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.queries) < 2 {
		t.Fatalf("expected at least 2 SELECT queries, got %v", conn.queries)
	}
	for i, q := range conn.queries {
		if !strings.Contains(strings.ToUpper(q), "FOR UPDATE") {
			t.Errorf("query[%d] missing FOR UPDATE locking clause: %s", i, q)
		}
	}
}
