package relation

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type auditOrderConnector struct {
	mu      sync.Mutex
	statIDs []int64
}

func (c *auditOrderConnector) Connect(context.Context) (driver.Conn, error) {
	return &auditOrderConn{parent: c}, nil
}
func (*auditOrderConnector) Driver() driver.Driver { return auditOrderDriver{} }

type auditOrderDriver struct{}

func (auditOrderDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

type auditOrderConn struct{ parent *auditOrderConnector }

func (*auditOrderConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*auditOrderConn) Close() error                        { return nil }
func (*auditOrderConn) Begin() (driver.Tx, error)           { return &auditOrderTx{}, nil }
func (*auditOrderConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &auditOrderTx{}, nil
}

func (c *auditOrderConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if strings.Contains(query, "relation_stats") {
		var uid int64
		if strings.Contains(query, "INSERT INTO") && len(args) >= 1 {
			uid, _ = args[0].Value.(int64)
		} else if strings.Contains(query, "UPDATE relation_stats") && len(args) >= 2 {
			uid, _ = args[1].Value.(int64)
		}
		c.parent.mu.Lock()
		c.parent.statIDs = append(c.parent.statIDs, uid)
		c.parent.mu.Unlock()
	}
	return driver.RowsAffected(1), nil
}

type auditOrderTx struct{}

func (*auditOrderTx) Commit() error   { return nil }
func (*auditOrderTx) Rollback() error { return nil }

func openAuditOrderRepo(t *testing.T) (*gorm.DB, *auditOrderConnector) {
	t.Helper()
	conn := &auditOrderConnector{}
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

// TestAudit_RelationFollowUnfollow_DeterministicLockOrder verifies relation_stats updates always
// lock the smaller user_id before the larger user_id to prevent AB-BA deadlocks on mutual actions.
func TestAudit_RelationFollowUnfollow_DeterministicLockOrder(t *testing.T) {
	cases := []struct {
		name      string
		follower  int64
		vlogger   int64
		unfollow  bool
		wantOrder [2]int64
	}{
		{"follow_asc", 5, 10, false, [2]int64{5, 10}},
		{"follow_desc", 10, 5, false, [2]int64{5, 10}},
		{"unfollow_asc", 5, 10, true, [2]int64{5, 10}},
		{"unfollow_desc", 10, 5, true, [2]int64{5, 10}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, conn := openAuditOrderRepo(t)
			repo := NewRepository(db)
			var err error
			if tc.unfollow {
				_, err = repo.Unfollow(context.Background(), tc.follower, tc.vlogger, nil)
			} else {
				_, err = repo.Follow(context.Background(), tc.follower, tc.vlogger, nil)
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			conn.mu.Lock()
			got := append([]int64(nil), conn.statIDs...)
			conn.mu.Unlock()
			if len(got) != 2 || got[0] != tc.wantOrder[0] || got[1] != tc.wantOrder[1] {
				t.Fatalf("relation_stats lock order = %v, want %v", got, tc.wantOrder)
			}
		})
	}
}
