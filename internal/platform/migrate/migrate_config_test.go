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

// legacyConfigTables 模拟 v22 之前的老库结构：配置项无 env 列、唯一索引只有
// (namespace,key)；命名空间带一个只做展示标签的 env 列与索引。
func legacyConfigTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	stmts := []string{
		"CREATE TABLE gov_config_namespace (id varchar(32) PRIMARY KEY, created_at datetime, updated_at datetime, deleted_at datetime, namespace varchar(96) NOT NULL, env varchar(32), `desc` varchar(255))",
		"CREATE UNIQUE INDEX idx_gov_config_namespace_namespace ON gov_config_namespace(namespace)",
		"CREATE INDEX idx_gov_config_namespace_env ON gov_config_namespace(env)",
		"CREATE INDEX idx_gov_config_namespace_deleted_at ON gov_config_namespace(deleted_at)",
		"CREATE TABLE gov_config_item (id varchar(32) PRIMARY KEY, created_at datetime, updated_at datetime, deleted_at datetime, namespace varchar(96) NOT NULL, key varchar(128) NOT NULL, value text, type varchar(16) DEFAULT 'string', encrypted numeric DEFAULT false, scope varchar(16) DEFAULT 'global', service varchar(96), updated_by varchar(64))",
		"CREATE UNIQUE INDEX uk_gov_config ON gov_config_item(namespace, key)",
		"CREATE INDEX idx_gov_config_item_namespace ON gov_config_item(namespace)",
		"CREATE INDEX idx_gov_config_item_key ON gov_config_item(key)",
		"CREATE INDEX idx_gov_config_item_deleted_at ON gov_config_item(deleted_at)",
		"INSERT INTO gov_config_namespace (id, namespace, env, `desc`) VALUES ('ns1', 'app', 'dev', '老标签')",
		"INSERT INTO gov_config_item (id, namespace, key, value) VALUES ('it1', 'app', 'flag', 'on')",
	}
	for _, sql := range stmts {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("建老表失败: %v\nSQL: %s", err, sql)
		}
	}
}

func configV22(t *testing.T) (*definition, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "gov.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	legacyConfigTables(t, db)
	r, err := New(db, config.Migration{Mode: "versioned"}, "sqlite", zap.NewNop(),
		[]any{&model.GovConfigNamespace{}, &model.GovConfigItem{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range r.definitions() {
		if d.Version == 22 {
			d := d
			return &d, db
		}
	}
	t.Fatal("缺少 v22 config_env_overrides 迁移")
	return nil, nil
}

// TestConfigEnvOverridesMigration 老库升级：配置项补 env 列（存量落基础层），
// 唯一索引放宽为 (namespace,env,key) 让同键可多环境各存一份；命名空间上仅作
// 展示的 env 列与索引被删除，避免两处表达同一概念。
func TestConfigEnvOverridesMigration(t *testing.T) {
	v22, db := configV22(t)
	m := db.Migrator()

	if err := v22.Up(context.Background(), db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if !m.HasColumn(&model.GovConfigItem{}, "env") {
		t.Fatal("迁移后配置项应新增 env 列")
	}
	if m.HasIndex(&model.GovConfigItem{}, "uk_gov_config") {
		t.Fatal("旧的 (namespace,key) 唯一索引应被删除，否则同键无法按环境覆盖")
	}
	if !m.HasIndex(&model.GovConfigItem{}, "uk_gov_config_env") {
		t.Fatal("应创建 (namespace,env,key) 唯一索引")
	}
	if m.HasColumn(&model.GovConfigNamespace{}, "env") {
		t.Fatal("命名空间上的展示标签列应被删除")
	}
	if m.HasIndex(&model.GovConfigNamespace{}, "idx_gov_config_namespace_env") {
		t.Fatal("命名空间 env 列上的索引应一并删除")
	}

	var env string
	if err := db.Raw("SELECT env FROM gov_config_item WHERE id = 'it1'").Scan(&env).Error; err != nil {
		t.Fatal(err)
	}
	if env != "" {
		t.Fatalf("存量配置项应落基础层（env 为空），实际 %q", env)
	}

	// 同键在其它环境各存一份允许，同环境重复仍被唯一索引拒绝。
	if err := db.Exec("INSERT INTO gov_config_item (id, namespace, env, key, value) VALUES ('it2', 'app', 'prod', 'flag', 'off')").Error; err != nil {
		t.Fatalf("同键的环境覆盖应可写入: %v", err)
	}
	if err := db.Exec("INSERT INTO gov_config_item (id, namespace, env, key, value) VALUES ('it3', 'app', 'prod', 'flag', 'dup')").Error; err == nil {
		t.Fatal("同 (namespace,env,key) 重复写入应被唯一索引拒绝")
	}

	if err := v22.Up(context.Background(), db); err != nil {
		t.Fatalf("重复执行应幂等: %v", err)
	}

	// 没装配置中心表的发行版直接跳过。
	empty, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "empty.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v22.Up(context.Background(), empty); err != nil {
		t.Fatalf("空库应跳过: %v", err)
	}
	if empty.Migrator().HasTable(&model.GovConfigItem{}) {
		t.Fatal("没有配置中心表的库不应被建出 gov_config_item")
	}
}

// TestConfigEnvOverridesMigrationDown 回滚恢复旧结构；数据无同键多环境时可用。
func TestConfigEnvOverridesMigrationDown(t *testing.T) {
	v22, db := configV22(t)
	ctx := context.Background()
	if err := v22.Up(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := v22.Down(ctx, db); err != nil {
		t.Fatalf("回滚失败: %v", err)
	}
	m := db.Migrator()
	if m.HasColumn(&model.GovConfigItem{}, "env") {
		t.Fatal("回滚后配置项不应再有 env 列")
	}
	if !m.HasIndex(&model.GovConfigItem{}, "uk_gov_config") {
		t.Fatal("回滚后应恢复 (namespace,key) 唯一索引")
	}
	if m.HasIndex(&model.GovConfigItem{}, "uk_gov_config_env") {
		t.Fatal("回滚后应删除 (namespace,env,key) 唯一索引")
	}
	if !m.HasColumn(&model.GovConfigNamespace{}, "env") {
		t.Fatal("回滚后命名空间应恢复 env 列")
	}
	if err := db.Exec("INSERT INTO gov_config_item (id, namespace, key, value) VALUES ('it9', 'app', 'flag', 'dup')").Error; err == nil {
		t.Fatal("回滚后旧唯一索引应生效")
	}
	if err := v22.Down(ctx, db); err != nil {
		t.Fatalf("重复回滚应幂等: %v", err)
	}
}
