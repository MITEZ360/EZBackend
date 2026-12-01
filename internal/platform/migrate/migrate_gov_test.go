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

// TestGovRouteSplitsMigration 老库（无 splits 列）升级后补列，存量规则保持旧语义。
//
// 存量规则只可能有单值 version，splits 为空串——数据面见到空分流表就走
// "只转发该版本"的老路径，不会因为多了个字段而突然把流量摊到所有实例上。
func TestGovRouteSplitsMigration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "gov.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	legacy := `CREATE TABLE gov_route (
		id varchar(32) PRIMARY KEY,
		name varchar(96) NOT NULL,
		priority integer DEFAULT 100,
		prefix varchar(255) NOT NULL,
		methods varchar(128),
		headers text,
		query text,
		service varchar(96) NOT NULL,
		version varchar(32),
		weight integer DEFAULT 100,
		strip numeric DEFAULT false,
		timeout_ms integer DEFAULT 0,
		retries integer DEFAULT 0,
		status varchar(16) DEFAULT 'draft'
	)`
	if err := db.Exec(legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO gov_route (id, name, prefix, service, version, status)
		VALUES ('r1', '老规则', '/api/v1/old', 'order-svc', 'v1', 'published')`).Error; err != nil {
		t.Fatal(err)
	}

	r, err := New(db, config.Migration{Mode: "versioned"}, "sqlite", zap.NewNop(),
		[]any{&model.GovRoute{}})
	if err != nil {
		t.Fatal(err)
	}
	var v16 *definition
	for _, d := range r.definitions() {
		if d.Version == 16 {
			d := d
			v16 = &d
		}
	}
	if v16 == nil {
		t.Fatal("缺少 v16 gov_route_splits 迁移")
	}

	m := db.Migrator()
	if m.HasColumn(&model.GovRoute{}, "Splits") {
		t.Fatal("前置条件不成立：旧表不该已有 splits")
	}
	if err := v16.Up(context.Background(), db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if !m.HasColumn(&model.GovRoute{}, "Splits") {
		t.Fatal("迁移后仍没有 splits 列")
	}

	var row struct {
		Splits  string
		Version string
	}
	if err := db.Raw(`SELECT splits, version FROM gov_route WHERE id = 'r1'`).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Splits != "" {
		t.Fatalf("存量规则的 splits 应为空，实际 %q", row.Splits)
	}
	if row.Version != "v1" {
		t.Fatalf("存量规则的单值版本不能被动过，实际 %q", row.Version)
	}

	if err := v16.Up(context.Background(), db); err != nil {
		t.Fatalf("重复执行应幂等: %v", err)
	}

	// 没装治理模块的发行版直接跳过，不能凭空建表。
	other, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "empty.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v16.Up(context.Background(), other); err != nil {
		t.Fatalf("空库应跳过: %v", err)
	}
	if other.Migrator().HasTable(&model.GovRoute{}) {
		t.Fatal("没有治理模块的发行版不该被建出 gov_route 表")
	}
}
