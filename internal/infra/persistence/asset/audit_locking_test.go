package asset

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

type auditAssetConnector struct {
	mu      sync.Mutex
	queries []string
}

func (c *auditAssetConnector) Connect(context.Context) (driver.Conn, error) {
	return &auditAssetConn{parent: c}, nil
}
func (*auditAssetConnector) Driver() driver.Driver { return auditAssetDriver{} }

type auditAssetDriver struct{}

func (auditAssetDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

type auditAssetConn struct{ parent *auditAssetConnector }

func (*auditAssetConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*auditAssetConn) Close() error                        { return nil }
func (*auditAssetConn) Begin() (driver.Tx, error)           { return &auditAssetTx{}, nil }
func (*auditAssetConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &auditAssetTx{}, nil
}

func (c *auditAssetConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.parent.mu.Lock()
	c.parent.queries = append(c.parent.queries, query)
	c.parent.mu.Unlock()
	return &auditAssetEmptyRows{}, nil
}

func (*auditAssetConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}

type auditAssetTx struct{}

func (*auditAssetTx) Commit() error   { return nil }
func (*auditAssetTx) Rollback() error { return nil }

type auditAssetEmptyRows struct{}

func (*auditAssetEmptyRows) Columns() []string         { return []string{"id"} }
func (*auditAssetEmptyRows) Close() error              { return nil }
func (*auditAssetEmptyRows) Next([]driver.Value) error { return io.EOF }

func TestAudit_DeleteFolder_EmitsForUpdateLock(t *testing.T) {
	conn := &auditAssetConnector{}
	sqlDB := sql.OpenDB(conn)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}

	repo := NewFavoriteRepository(db)
	_ = repo.DeleteFolder(context.Background(), 1, 99)

	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.queries) == 0 {
		t.Fatalf("expected SELECT query from DeleteFolder")
	}
	if !strings.Contains(strings.ToUpper(conn.queries[0]), "FOR UPDATE") {
		t.Fatalf("DeleteFolder query missing FOR UPDATE lock: %s", conn.queries[0])
	}
}
