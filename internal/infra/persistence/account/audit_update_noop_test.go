package account

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sync"
	"testing"

	domainaccount "github.com/Tidehyc/gorangefeed/internal/domain/account"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type auditAccountConnector struct {
	mu           sync.Mutex
	rowsAffected int64
	existsCount  int64
}

func (c *auditAccountConnector) Connect(context.Context) (driver.Conn, error) {
	return &auditAccountConn{parent: c}, nil
}
func (*auditAccountConnector) Driver() driver.Driver { return auditAccountDriver{} }

type auditAccountDriver struct{}

func (auditAccountDriver) Open(string) (driver.Conn, error) { return nil, errors.New("unused") }

type auditAccountConn struct{ parent *auditAccountConnector }

func (*auditAccountConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*auditAccountConn) Close() error                        { return nil }
func (*auditAccountConn) Begin() (driver.Tx, error)           { return &auditAccountTx{}, nil }
func (*auditAccountConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &auditAccountTx{}, nil
}

type auditAccountTx struct{}

func (*auditAccountTx) Commit() error   { return nil }
func (*auditAccountTx) Rollback() error { return nil }

func (c *auditAccountConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	c.parent.mu.Lock()
	cnt := c.parent.existsCount
	c.parent.mu.Unlock()
	return &auditCountRows{val: cnt}, nil
}

func (c *auditAccountConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	c.parent.mu.Lock()
	ra := c.parent.rowsAffected
	c.parent.mu.Unlock()
	return driver.RowsAffected(ra), nil
}

type auditCountRows struct {
	val  int64
	done bool
}

func (*auditCountRows) Columns() []string { return []string{"count"} }
func (*auditCountRows) Close() error      { return nil }
func (r *auditCountRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.val
	return nil
}

func openAuditAccountDB(t *testing.T, rowsAffected, existsCount int64) domainaccount.Repository {
	t.Helper()
	conn := &auditAccountConnector{rowsAffected: rowsAffected, existsCount: existsCount}
	sqlDB := sql.OpenDB(conn)
	t.Cleanup(func() { _ = sqlDB.Close() })

	db, err := gorm.Open(mysql.New(mysql.Config{
		Conn:                      sqlDB,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	return NewRepository(db)
}

func TestAudit_AccountUpdates_DistinguishNoopFromNotFound(t *testing.T) {
	ctx := context.Background()

	t.Run("existing user with unchanged values returns nil", func(t *testing.T) {
		repo := openAuditAccountDB(t, 0, 1)
		if err := repo.UpdateProfile(ctx, 1, "same", "same"); err != nil {
			t.Errorf("UpdateProfile err = %v, want nil", err)
		}
		if err := repo.UpdateAvatar(ctx, 1, "same.png"); err != nil {
			t.Errorf("UpdateAvatar err = %v, want nil", err)
		}
		if err := repo.UpdateStatus(ctx, 1, domainaccount.UserStatusActive); err != nil {
			t.Errorf("UpdateStatus err = %v, want nil", err)
		}
	})

	t.Run("missing user returns ErrUserNotFound", func(t *testing.T) {
		repo := openAuditAccountDB(t, 0, 0)
		if err := repo.UpdateProfile(ctx, 999, "a", "b"); !errors.Is(err, domainaccount.ErrUserNotFound) {
			t.Errorf("UpdateProfile err = %v, want ErrUserNotFound", err)
		}
		if err := repo.UpdateAvatar(ctx, 999, "a.png"); !errors.Is(err, domainaccount.ErrUserNotFound) {
			t.Errorf("UpdateAvatar err = %v, want ErrUserNotFound", err)
		}
		if err := repo.UpdateStatus(ctx, 999, domainaccount.UserStatusSuspended); !errors.Is(err, domainaccount.ErrUserNotFound) {
			t.Errorf("UpdateStatus err = %v, want ErrUserNotFound", err)
		}
	})
}
