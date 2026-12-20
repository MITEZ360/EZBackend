package migrate

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
)

// TestNewsPremiumMigration 老库（无 premium 列）升级后补列且存量默认为 false。
func TestNewsPremiumMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "news.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	legacy := `CREATE TABLE news_article (
		id varchar(32) PRIMARY KEY,
		source_id varchar(32) NOT NULL,
		external_id varchar(160) NOT NULL,
		title varchar(300) NOT NULL,
		category varchar(32) NOT NULL,
		status integer DEFAULT 1
	)`
	if err := db.Exec(legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO news_article (id, source_id, external_id, title, category, status)
		VALUES ('n1', 's1', 'e1', '老数据', 'tech', 1)`).Error; err != nil {
		t.Fatal(err)
	}
	r, err := New(db, config.Migration{Mode: "versioned"}, "sqlite", nil, []any{&model.NewsArticle{}})
	if err != nil {
		t.Fatal(err)
	}
	var v23 *definition
	for _, d := range r.definitions() {
		if d.Version == 23 {
			d := d
			v23 = &d
		}
	}
	if v23 == nil {
		t.Fatal("缺少 v23 news_premium 迁移")
	}
	if db.Migrator().HasColumn(&model.NewsArticle{}, "Premium") {
		t.Fatal("前置条件不成立：旧表不该已有 premium 列")
	}
	if err := v23.Up(context.Background(), db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if !db.Migrator().HasColumn(&model.NewsArticle{}, "Premium") {
		t.Fatal("迁移后仍没有 premium 列")
	}
	var row struct{ Premium bool }
	if err := db.Raw(`SELECT premium FROM news_article WHERE id = 'n1'`).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Premium {
		t.Fatal("存量数据 premium 应为 false")
	}
	// 重复执行幂等。
	if err := v23.Up(context.Background(), db); err != nil {
		t.Fatalf("重复迁移应幂等: %v", err)
	}
	// 回滚删列。
	if err := v23.Down(context.Background(), db); err != nil {
		t.Fatalf("回滚失败: %v", err)
	}
	if db.Migrator().HasColumn(&model.NewsArticle{}, "Premium") {
		t.Fatal("回滚后仍保留 premium 列")
	}
}
