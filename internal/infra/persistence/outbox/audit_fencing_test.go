package outbox

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	domainoutbox "github.com/Tidehyc/gorangefeed/internal/domain/outbox"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type auditOutboxConnector struct {
	mu           sync.Mutex
	queries      []string
	execs        []string
	rowsAffected int64
}

func (c *auditOutboxConnector) Connect(context.Context) (driver.Conn, error) {
	return &auditOutboxConn{parent: c}, nil
}
func (*auditOutboxConnector) Driver() driver.Driver { return auditOutboxDriver{} }

type auditOutboxDriver struct{}

func (auditOutboxDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

type auditOutboxConn struct{ parent *auditOutboxConnector }

func (*auditOutboxConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*auditOutboxConn) Close() error                        { return nil }
func (*auditOutboxConn) Begin() (driver.Tx, error)           { return &auditOutboxTx{}, nil }
func (*auditOutboxConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &auditOutboxTx{}, nil
}

func (c *auditOutboxConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.parent.mu.Lock()
	c.parent.queries = append(c.parent.queries, query)
	c.parent.mu.Unlock()
	return &auditOutboxEmptyRows{}, nil
}

func (c *auditOutboxConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.parent.mu.Lock()
	c.parent.execs = append(c.parent.execs, query)
	ra := c.parent.rowsAffected
	c.parent.mu.Unlock()
	return driver.RowsAffected(ra), nil
}

type auditOutboxTx struct{}

func (*auditOutboxTx) Commit() error   { return nil }
func (*auditOutboxTx) Rollback() error { return nil }

type auditOutboxEmptyRows struct{}

func (*auditOutboxEmptyRows) Columns() []string         { return []string{"id"} }
func (*auditOutboxEmptyRows) Close() error              { return nil }
func (*auditOutboxEmptyRows) Next([]driver.Value) error { return io.EOF }

func openAuditOutboxDB(t *testing.T, rowsAffected int64) (*gorm.DB, *auditOutboxConnector) {
	t.Helper()
	conn := &auditOutboxConnector{rowsAffected: rowsAffected}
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

func TestAudit_OutboxClaimLease_UsesSkipLockedAndIdxDispatchOrder(t *testing.T) {
	db, conn := openAuditOutboxDB(t, 0)
	repo := NewRepository(db)

	_, err := repo.ClaimLease(context.Background(), "tok-1", 30*time.Second, 20)
	if err != nil {
		t.Fatalf("ClaimLease: %v", err)
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()
	var found bool
	for _, q := range conn.queries {
		upper := strings.ToUpper(q)
		if strings.Contains(upper, "FOR UPDATE SKIP LOCKED") &&
			strings.Contains(upper, "ORDER BY NEXT_RETRY_AT") &&
			strings.Index(upper, "NEXT_RETRY_AT") < strings.LastIndex(upper, "ID") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ClaimLease did not emit SELECT ... ORDER BY next_retry_at, id ... FOR UPDATE SKIP LOCKED; queries=%v execs=%v", conn.queries, conn.execs)
	}
}

func TestAudit_OutboxMarkSentAndFailed_EnforceLeaseTokenFencing(t *testing.T) {
	db, conn := openAuditOutboxDB(t, 0)
	repo := NewRepository(db)

	if err := repo.MarkSent(context.Background(), "evt-1", "tok-stale"); !errors.Is(err, domainoutbox.ErrLeaseLost) {
		t.Fatalf("MarkSent with RowsAffected=0 err = %v, want ErrLeaseLost", err)
	}
	if err := repo.MarkFailedWithBackoff(context.Background(), "evt-1", "tok-stale", time.Now().Add(time.Second), "boom", false); !errors.Is(err, domainoutbox.ErrLeaseLost) {
		t.Fatalf("MarkFailedWithBackoff with RowsAffected=0 err = %v, want ErrLeaseLost", err)
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.execs) != 2 {
		t.Fatalf("expected 2 UPDATE execs, got %v", conn.execs)
	}
	for i, q := range conn.execs {
		lower := strings.ToLower(q)
		if !strings.Contains(lower, "lease_token = ?") || !strings.Contains(lower, "status = ?") {
			t.Errorf("exec[%d] missing lease_token/status fencing predicate: %s", i, q)
		}
	}
}
