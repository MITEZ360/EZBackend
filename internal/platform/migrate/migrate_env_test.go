package migrate

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
)

// TestSysEnvironmentMigration v17 给老库补出环境清单表。
//
// 新表没有存量语义要迁移，验证两件事：老库（已到 v16）能补上这张表，
// 以及重复执行不报错——版本表可能因为手工干预而重放。
func TestSysEnvironmentMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "env.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}

	r, err := New(db, config.Migration{Mode: "versioned"}, "sqlite", zap.NewNop(),
		[]any{&model.SysEnvironment{}})
	if err != nil {
		t.Fatal(err)
	}
	var v17 *definition
	for _, d := range r.definitions() {
		if d.Version == 17 {
			d := d
			v17 = &d
		}
	}
	if v17 == nil {
		t.Fatal("缺少 v17 sys_environment 迁移")
	}

	if db.Migrator().HasTable(&model.SysEnvironment{}) {
		t.Fatal("前置条件不成立：旧库不该已有环境表")
	}
	if err := v17.Up(context.Background(), db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if !db.Migrator().HasTable(&model.SysEnvironment{}) {
		t.Fatal("迁移后仍没有环境表")
	}
	// 迁移只建表不写数据：初始记录由模块按 app.env 补，避免迁移依赖具体部署。
	var n int64
	db.Model(&model.SysEnvironment{}).Count(&n)
	if n != 0 {
		t.Fatalf("迁移不应写入记录，实际 %d 条", n)
	}

	if err := v17.Up(context.Background(), db); err != nil {
		t.Fatalf("重复执行应幂等: %v", err)
	}
	// env 唯一索引要真的建出来，否则"同一标识两条记录"会悄无声息地写进去。
	if !db.Migrator().HasIndex(&model.SysEnvironment{}, "Env") {
		t.Fatal("缺少 env 唯一索引")
	}

	if err := v17.Down(context.Background(), db); err != nil {
		t.Fatalf("回滚失败: %v", err)
	}
	if db.Migrator().HasTable(&model.SysEnvironment{}) {
		t.Fatal("回滚后环境表应被删除")
	}
}

// TestSysEnvironmentSourceMigration v18 给老库的环境表补 source 列。
//
// 存量记录都是管理员手工录的，回填成 ui；不填的话页面上会出现一条既不能
// 编辑地址也删不掉的"幽灵配置条目"。
func TestSysEnvironmentSourceMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "env.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(db, config.Migration{Mode: "versioned"}, "sqlite", zap.NewNop(),
		[]any{&model.SysEnvironment{}})
	if err != nil {
		t.Fatal(err)
	}
	var v17, v18 *definition
	for _, d := range r.definitions() {
		switch d.Version {
		case 17:
			d := d
			v17 = &d
		case 18:
			d := d
			v18 = &d
		}
	}
	if v18 == nil {
		t.Fatal("缺少 v18 sys_environment_source 迁移")
	}
	ctx := context.Background()
	if err := v17.Up(ctx, db); err != nil {
		t.Fatalf("v17 建表失败: %v", err)
	}
	// 造出 v17 时代的表结构（没有 source 列）与两条存量记录。
	if err := db.Migrator().DropColumn(&model.SysEnvironment{}, "Source"); err != nil {
		t.Fatalf("模拟旧表失败: %v", err)
	}
	if db.Migrator().HasColumn(&model.SysEnvironment{}, "Source") {
		t.Fatal("前置条件不成立：旧表不该有 source 列")
	}
	if err := db.Exec(`INSERT INTO sys_environment (id, name, env, scheme, host, port, color, current, sort, status)
		VALUES ('1', '开发环境', 'dev', 'http', '127.0.0.1', 9000, '#6366f1', 0, 0, 1),
		       ('2', '生产环境', 'prod', 'https', 'ops.example.com', 443, '#f04438', 0, 0, 1)`).Error; err != nil {
		t.Fatalf("写入存量记录失败: %v", err)
	}

	if err := v18.Up(ctx, db); err != nil {
		t.Fatalf("v18 迁移失败: %v", err)
	}
	if !db.Migrator().HasColumn(&model.SysEnvironment{}, "Source") {
		t.Fatal("迁移后仍缺 source 列")
	}
	var rows []model.SysEnvironment
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("存量记录丢失，实际 %d 条", len(rows))
	}
	for _, row := range rows {
		if row.Source != model.EnvSourceUI {
			t.Fatalf("%s 的 source 应回填为 ui，实际 %q", row.Env, row.Source)
		}
	}
	if err := v18.Up(ctx, db); err != nil {
		t.Fatalf("重复执行应幂等: %v", err)
	}
	if err := v18.Down(ctx, db); err != nil {
		t.Fatalf("回滚失败: %v", err)
	}
	if db.Migrator().HasColumn(&model.SysEnvironment{}, "Source") {
		t.Fatal("回滚后 source 列应被删除")
	}
}
