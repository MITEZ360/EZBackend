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

// TestNewsContentFormatMigration 老库（无 content_format 列）升级后必须补列，
// 且存量数据一律为 plain。
//
// 这是最容易出事的一类迁移：列加上了但默认值是空串，消费端拿到 format=""
// 不知道该按什么渲染，只能回退成"猜"。SQLite 的 ADD COLUMN 会按 DEFAULT 填
// 存量行，MySQL 也一样——前提是模型里写的是 default:plain 而不是仅 not null。
func TestNewsContentFormatMigration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "news.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟加这一列之前的表结构：只建必需列，没有 content_format
	legacy := `CREATE TABLE news_article (
		id varchar(32) PRIMARY KEY,
		source_id varchar(32) NOT NULL,
		external_id varchar(160) NOT NULL,
		title varchar(300) NOT NULL,
		content text,
		category varchar(32) NOT NULL,
		published_at datetime,
		ingested_at datetime,
		status integer DEFAULT 1
	)`
	if err := db.Exec(legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO news_article (id, source_id, external_id, title, content, category, status)
		VALUES ('n1', 's1', 'e1', '老数据', '正文', 'tech', 1)`).Error; err != nil {
		t.Fatal(err)
	}

	r, err := New(db, config.Migration{Mode: "versioned"}, "sqlite", zap.NewNop(),
		[]any{&model.NewsArticle{}})
	if err != nil {
		t.Fatal(err)
	}

	var v15 *definition
	for _, d := range r.definitions() {
		if d.Version == 15 {
			d := d
			v15 = &d
		}
	}
	if v15 == nil {
		t.Fatal("缺少 v15 news_content_format 迁移")
	}

	m := db.Migrator()
	if m.HasColumn(&model.NewsArticle{}, "ContentFormat") {
		t.Fatal("前置条件不成立：旧表不该已有 content_format")
	}
	if err := v15.Up(context.Background(), db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if !m.HasColumn(&model.NewsArticle{}, "ContentFormat") {
		t.Fatal("迁移后仍没有 content_format 列")
	}

	var row struct {
		ContentFormat string
	}
	if err := db.Raw(`SELECT content_format FROM news_article WHERE id = 'n1'`).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.ContentFormat != model.ContentFormatPlain {
		t.Fatalf("存量数据应回填为 plain，实际 %q", row.ContentFormat)
	}

	// 幂等：重复执行不能报错（升级中断后重跑是常态）
	if err := v15.Up(context.Background(), db); err != nil {
		t.Fatalf("重复执行应幂等: %v", err)
	}

	// 没有资讯表的发行版（base / gov）应当直接跳过，不能凭空空建表
	other, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "empty.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := v15.Up(context.Background(), other); err != nil {
		t.Fatalf("空库应跳过: %v", err)
	}
	if other.Migrator().HasTable(&model.NewsArticle{}) {
		t.Fatal("没有资讯模块的发行版不该被建出 news_article 表")
	}
}
