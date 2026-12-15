package database

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

type migModel struct {
	ID   string `gorm:"primaryKey;size:32"`
	Name string `gorm:"size:64"`
}

func (migModel) TableName() string { return "t_mig_model" }

func TestSemconvSystem(t *testing.T) {
	cases := map[string]string{
		"postgres":   "postgresql",
		"PostgreSQL": "postgresql",
		" mysql ":    "mysql",
		"mariadb":    "mysql",
		"sqlite3":    "sqlite",
		"oracle":     "other_sql",
		"":           "other_sql",
	}
	for in, want := range cases {
		if got := SemconvSystem(in); got != want {
			t.Fatalf("SemconvSystem(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestAtLeast(t *testing.T) {
	if got := atLeast(0, 10); got != 10 {
		t.Fatalf("低于下限应取下限，实际 %d", got)
	}
	if got := atLeast(20, 10); got != 20 {
		t.Fatalf("高于下限应原样返回，实际 %d", got)
	}
}

// 装配入口：Open 建库并完成连接池配置，随后 Migrate/Health/Stats 都能工作。
func TestOpenSQLiteAndHelpers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "tenon.db")
	db, err := Open(config.DB{Driver: "sqlite", DSN: path, LogLevel: "info"}, nil)
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	if err := Health(context.Background(), db); err != nil {
		t.Fatalf("健康检查应通过: %v", err)
	}
	stats, err := Stats(db)
	if err != nil {
		t.Fatalf("读取连接池统计失败: %v", err)
	}
	if stats.MaxOpen < 10 {
		t.Fatalf("连接池上限应至少 10（atLeast 兜底），实际 %d", stats.MaxOpen)
	}
	if err := Migrate(db, &migModel{}); err != nil {
		t.Fatalf("自动迁移失败: %v", err)
	}
	if !db.Migrator().HasTable(&migModel{}) {
		t.Fatal("迁移后表应存在")
	}
	if err := db.Create(&migModel{ID: "m1", Name: "ok"}).Error; err != nil {
		t.Fatalf("写入失败: %v", err)
	}

	// 关闭底层连接后，健康检查与迁移都必须返回错误
	sqlDB, _ := db.DB()
	_ = sqlDB.Close()
	if err := Health(context.Background(), db); err == nil {
		t.Fatal("连接已关闭，健康检查应报错")
	}
	if err := Migrate(db, &migModel{}); err == nil {
		t.Fatal("连接已关闭，迁移应报错")
	}
}

func TestOpenRejectsUnsupportedDriver(t *testing.T) {
	if _, err := Open(config.DB{Driver: "oracle", DSN: "x"}, zap.NewNop()); err == nil {
		t.Fatal("不支持的驱动应报错")
	} else if !strings.Contains(err.Error(), "不支持的数据库驱动") {
		t.Fatalf("错误信息应说明驱动不支持，实际: %v", err)
	}
}

func TestDialectorFor(t *testing.T) {
	// 目录不可创建：父路径是普通文件，MkdirAll 必失败
	file := filepath.Join(t.TempDir(), "occupied")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatalf("写占位文件失败: %v", err)
	}
	_, err := dialectorFor(config.DB{Driver: "sqlite", DSN: filepath.Join(file, "tenon.db")})
	if err == nil || !strings.Contains(err.Error(), "创建数据目录失败") {
		t.Fatalf("应返回创建数据目录失败，实际: %v", err)
	}
	// 默认 DSN 与各驱动都能构造出 dialector（不实际连接）
	if d, err := dialectorFor(config.DB{}); err != nil || d == nil {
		t.Fatalf("默认 sqlite 应构造成功: %v", err)
	}
	if d, err := dialectorFor(config.DB{Driver: "mysql", DSN: "user:pass@tcp(127.0.0.1:3306)/tenon"}); err != nil || d == nil {
		t.Fatalf("mysql dialector 构造失败: %v", err)
	}
	if d, err := dialectorFor(config.DB{Driver: "postgres", DSN: "host=127.0.0.1 user=u dbname=d"}); err != nil || d == nil {
		t.Fatalf("postgres dialector 构造失败: %v", err)
	}
}
