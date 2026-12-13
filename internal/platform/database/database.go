// Package database 封装 GORM 初始化、连接池调优、自动迁移与健康检查。
package database

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/logger"
)

// Open 根据配置创建数据库连接。默认使用纯 Go 的 SQLite 驱动，零外部依赖即可启动；
// 生产可通过配置切换到 MySQL / PostgreSQL。
func Open(cfg config.DB, log *zap.Logger) (*gorm.DB, error) {
	if log == nil {
		log = zap.NewNop()
	}
	dialector, err := dialectorFor(cfg)
	if err != nil {
		return nil, err
	}
	gcfg := &gorm.Config{
		Logger:                                   logger.Gorm(log, cfg),
		NowFunc:                                  func() time.Time { return time.Now().Local() },
		DisableForeignKeyConstraintWhenMigrating: true,
		PrepareStmt:                              true,
		SkipDefaultTransaction:                   false,
	}
	db, err := gorm.Open(dialector, gcfg)
	if err != nil {
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(atLeast(cfg.MaxOpenConns, 10))
	sqlDB.SetMaxIdleConns(atLeast(cfg.MaxIdleConns, 5))
	if cfg.ConnMaxLifetime > 0 {
		sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	}
	if cfg.ConnMaxIdleTime > 0 {
		sqlDB.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("数据库连通性检查失败: %w", err)
	}
	if cfg.LogLevel == "info" {
		db = db.Debug()
	}
	return db, nil
}

func dialectorFor(cfg config.DB) (gorm.Dialector, error) {
	switch cfg.ResolveDriver() {
	case "mysql":
		dsn := cfg.DSN
		if !strings.Contains(dsn, "parseTime") {
			sep := "?"
			if strings.Contains(dsn, "?") {
				sep = "&"
			}
			dsn += sep + "parseTime=True&loc=Local&charset=utf8mb4&collation=utf8mb4_unicode_ci"
		}
		return mysql.Open(dsn), nil
	case "postgres":
		return postgres.Open(cfg.DSN), nil
	case "sqlite", "":
		path := strings.TrimPrefix(cfg.DSN, "file:")
		if path == "" {
			path = "data/tenon.db"
		}
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("创建数据目录失败: %w", err)
			}
		}
		// _pragma 参数提升并发写入稳定性
		return sqlite.Open(path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)"), nil
	}
	return nil, fmt.Errorf("不支持的数据库驱动: %s", cfg.ResolveDriver())
}

func atLeast(v, min int) int {
	if v < min {
		return min
	}
	return v
}

// Migrate 执行自动迁移。
func Migrate(db *gorm.DB, models ...any) error {
	if err := db.AutoMigrate(models...); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}
	return nil
}

// Health 检查数据库可用性。
func Health(ctx context.Context, db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

// Stats 返回连接池统计，用于监控面板。
// PoolStats 是连接池状态。
//
// 字段与指标 db_client_connection_* 同源同义（Collector 读的也是 sql.DB.Stats），
// 单位写进名字：等待时长给秒（float64），由展示层决定怎么格式化。
type PoolStats struct {
	OpenConnections     int     `json:"openConnections"`
	InUse               int     `json:"inUse"`
	Idle                int     `json:"idle"`
	MaxOpen             int     `json:"maxOpen"`
	WaitCount           int64   `json:"waitCount"`
	WaitDurationSeconds float64 `json:"waitDurationSeconds"`
}

// Stats 返回连接池状态；取不到时返回零值并带错误说明。
func Stats(db *gorm.DB) (PoolStats, error) {
	sqlDB, err := db.DB()
	if err != nil {
		return PoolStats{}, err
	}
	s := sqlDB.Stats()
	return PoolStats{
		OpenConnections:     s.OpenConnections,
		InUse:               s.InUse,
		Idle:                s.Idle,
		MaxOpen:             s.MaxOpenConnections,
		WaitCount:           s.WaitCount,
		WaitDurationSeconds: s.WaitDuration.Seconds(),
	}, nil
}

// Paginate 是通用的分页 Scope。
func Paginate(page, size int) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if page <= 0 {
			page = 1
		}
		if size <= 0 {
			size = 20
		}
		return db.Offset((page - 1) * size).Limit(size)
	}
}

var _ gormlogger.Interface

// SemconvSystem 把驱动名映射为 OpenTelemetry 语义约定的 db.system.name。
//
// 有 well-known 值时必须用规范写法：`postgresql` 而不是 `postgres`，
// 否则采集端要额外写一层映射，跨系统的看板与告警模板也用不了。
// 未知驱动按规范兜底 `other_sql`。
func SemconvSystem(driver string) string {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "postgres", "postgresql":
		return "postgresql"
	case "mysql", "mariadb":
		return "mysql"
	case "sqlite", "sqlite3":
		return "sqlite" // 规范中为 Development 值，但仍是唯一的名称
	default:
		return "other_sql"
	}
}
