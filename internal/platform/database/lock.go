package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"gorm.io/gorm"
)

const migrationLockName = "tenon:migrate"

// WithMigrationLock 在数据库侧串行化多副本启动时的迁移与种子过程。
//
// SQLite 只有一个进程读写，直接执行；MySQL 用 GET_LOCK、PostgreSQL 用
// pg_advisory_lock，均为会话级锁，必须在同一个 *sql.Conn 上获取和释放，
// 不能走连接池（换了连接释放锁会失败，锁会一直占到连接回收）。
func WithMigrationLock(ctx context.Context, db *gorm.DB, fn func() error) error {
	if db == nil {
		return fn()
	}
	var (
		conn *sql.Conn
		err  error
	)
	switch db.Dialector.Name() {
	case "sqlite", "sqlite3":
		return fn()
	case "mysql":
		conn, err = acquireConn(ctx, db)
		if err != nil {
			return err
		}
		defer conn.Close()
		var got sql.NullInt64
		if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", migrationLockName, 30).Scan(&got); err != nil {
			return fmt.Errorf("获取 MySQL 迁移锁失败: %w", err)
		}
		if !got.Valid || got.Int64 != 1 {
			return fmt.Errorf("等待 MySQL 迁移锁超时")
		}
		defer func() {
			_, _ = conn.ExecContext(context.Background(), "SELECT RELEASE_LOCK(?)", migrationLockName)
		}()
		return fn()
	case "postgres":
		conn, err = acquireConn(ctx, db)
		if err != nil {
			return err
		}
		defer conn.Close()
		// pg_advisory_lock 在会话上等待，超时交给调用方 context。
		if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", int64(0x74656e6f6e)); err != nil {
			return fmt.Errorf("获取 PostgreSQL 迁移锁失败: %w", err)
		}
		defer func() {
			_, _ = conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", int64(0x74656e6f6e))
		}()
		return fn()
	default:
		return fn()
	}
}

func acquireConn(ctx context.Context, db *gorm.DB) (*sql.Conn, error) {
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("获取数据库连接失败: %w", err)
	}
	cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	conn, err := sqlDB.Conn(cctx)
	if err != nil {
		return nil, fmt.Errorf("获取迁移锁连接失败: %w", err)
	}
	return conn, nil
}
