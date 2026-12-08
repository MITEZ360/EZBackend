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

// TestUserThemeMigration v20 给老库的用户表补出外观偏好列。
//
// 存量语义：老用户从未设置过主题，列留空即表示「跟随本机缓存与出厂配色」，
// 所以这里只验结构，不验数据回填。
func TestUserThemeMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "theme.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// 前置：老库的用户表没有 Theme 列
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}

	r, err := New(db, config.Migration{Mode: "versioned"}, "sqlite", zap.NewNop(),
		[]any{&model.User{}})
	if err != nil {
		t.Fatal(err)
	}
	var v20 *definition
	for _, d := range r.definitions() {
		if d.Version == 20 {
			d := d
			v20 = &d
		}
	}
	if v20 == nil {
		t.Fatal("缺少 v20 user_theme 迁移")
	}

	// 造一条老数据，迁移后必须原样保留
	old := model.User{Username: "legacy", Password: "x", Status: 1}
	db.Create(&old)

	if err := v20.Up(context.Background(), db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if !db.Migrator().HasColumn(&model.User{}, "Theme") {
		t.Fatal("迁移后仍没有 theme 列")
	}
	if err := v20.Up(context.Background(), db); err != nil {
		t.Fatalf("重复执行应幂等: %v", err)
	}

	var got model.User
	if err := db.Where("username = ?", "legacy").First(&got).Error; err != nil {
		t.Fatalf("老数据丢失: %v", err)
	}
	if got.Theme != "" {
		t.Fatalf("存量用户主题应为空，实际 %q", got.Theme)
	}

	if err := v20.Down(context.Background(), db); err != nil {
		t.Fatalf("回滚失败: %v", err)
	}
	if db.Migrator().HasColumn(&model.User{}, "Theme") {
		t.Fatal("回滚后仍存在 theme 列")
	}
}
