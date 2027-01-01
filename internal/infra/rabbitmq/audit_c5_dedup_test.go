package rabbitmq

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type auditC5RecordedStmt struct {
	query string
	args  []driver.NamedValue
}

type auditC5Connector struct {
	mu      sync.Mutex
	queries []auditC5RecordedStmt
	execs   []auditC5RecordedStmt
}

func (c *auditC5Connector) Connect(context.Context) (driver.Conn, error) {
	return &auditC5Conn{parent: c}, nil
}
func (*auditC5Connector) Driver() driver.Driver { return auditC5Driver{} }

type auditC5Driver struct{}

func (auditC5Driver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

type auditC5Conn struct{ parent *auditC5Connector }

func (*auditC5Conn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*auditC5Conn) Close() error                        { return nil }
func (*auditC5Conn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }

func (c *auditC5Conn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.parent.mu.Lock()
	c.parent.queries = append(c.parent.queries, auditC5RecordedStmt{query: query, args: args})
	c.parent.mu.Unlock()
	return &auditC5CountRows{value: 0}, nil
}

func (c *auditC5Conn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.parent.mu.Lock()
	c.parent.execs = append(c.parent.execs, auditC5RecordedStmt{query: query, args: args})
	c.parent.mu.Unlock()
	return driver.RowsAffected(1), nil
}

type auditC5CountRows struct {
	value int64
	done  bool
}

func (*auditC5CountRows) Columns() []string { return []string{"count"} }
func (*auditC5CountRows) Close() error      { return nil }
func (r *auditC5CountRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.value
	return nil
}

func openAuditC5DB(t *testing.T) (*gorm.DB, *auditC5Connector) {
	t.Helper()
	conn := &auditC5Connector{}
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

func TestAudit_C5_DeduplicatorSQLIncludesConsumerGroup(t *testing.T) {
	db, conn := openAuditC5DB(t)
	dedup := NewDeduplicator(db)
	ctx := context.Background()

	if _, err := dedup.MarkConsumed(ctx, "", "evt-1"); err == nil {
		t.Fatalf("expected error for empty consumerGroup in MarkConsumed")
	}
	if _, err := dedup.MarkConsumed(ctx, strings.Repeat("a", 65), "evt-1"); err == nil {
		t.Fatalf("expected error for >64 byte consumerGroup in MarkConsumed")
	}
	if _, err := dedup.IsConsumed(ctx, "", "evt-1"); err == nil {
		t.Fatalf("expected error for empty consumerGroup in IsConsumed")
	}

	isNew, err := dedup.MarkConsumed(ctx, ConsumerGroupHotRank, "evt-shared-1")
	if err != nil || !isNew {
		t.Fatalf("MarkConsumed: isNew=%v err=%v", isNew, err)
	}
	consumed, err := dedup.IsConsumed(ctx, ConsumerGroupNotification, "evt-shared-1")
	if err != nil || consumed {
		t.Fatalf("IsConsumed: consumed=%v err=%v", consumed, err)
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.execs) != 1 {
		t.Fatalf("expected 1 INSERT exec, got %d", len(conn.execs))
	}
	if !strings.Contains(conn.execs[0].query, "consumer_group") {
		t.Fatalf("INSERT missing consumer_group column: %s", conn.execs[0].query)
	}
	if got := conn.execs[0].args[1].Value; got != ConsumerGroupHotRank {
		t.Fatalf("INSERT consumer_group arg = %v, want %s", got, ConsumerGroupHotRank)
	}

	if len(conn.queries) != 1 {
		t.Fatalf("expected 1 SELECT query, got %d", len(conn.queries))
	}
	if !strings.Contains(conn.queries[0].query, "consumer_group = ?") {
		t.Fatalf("SELECT missing consumer_group filter: %s", conn.queries[0].query)
	}
	if got := conn.queries[0].args[1].Value; got != ConsumerGroupNotification {
		t.Fatalf("SELECT consumer_group arg = %v, want %s", got, ConsumerGroupNotification)
	}
}

func TestAudit_C5_Migration000016Contract(t *testing.T) {
	upPath := filepath.Join("..", "..", "..", "migrations", "000016_add_consumer_group_to_consumed_events.up.sql")
	downPath := filepath.Join("..", "..", "..", "migrations", "000016_add_consumer_group_to_consumed_events.down.sql")

	upBytes, err := os.ReadFile(upPath)
	if err != nil {
		t.Fatalf("read up migration: %v", err)
	}
	upSQL := string(upBytes)
	for _, want := range []string{
		"ADD COLUMN consumer_group VARCHAR(64) NOT NULL DEFAULT 'legacy'",
		"DROP PRIMARY KEY",
		"ADD PRIMARY KEY (event_id, consumer_group)",
	} {
		if !strings.Contains(upSQL, want) {
			t.Errorf("up migration missing %q:\n%s", want, upSQL)
		}
	}

	downBytes, err := os.ReadFile(downPath)
	if err != nil {
		t.Fatalf("read down migration: %v", err)
	}
	downSQL := string(downBytes)
	for _, want := range []string{
		"DELETE c1 FROM consumed_events c1",
		"c1.event_id = c2.event_id",
		"DROP COLUMN consumer_group",
		"ADD PRIMARY KEY (event_id)",
	} {
		if !strings.Contains(downSQL, want) {
			t.Errorf("down migration missing %q:\n%s", want, downSQL)
		}
	}
}
