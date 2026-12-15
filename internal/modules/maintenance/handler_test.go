package maintenance

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/platform/backup"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/migrate"
)

type maintenanceEnv struct {
	handler   *Handler
	db        *gorm.DB
	backupDir string
}

func newMaintenanceEnv(t *testing.T) *maintenanceEnv {
	t.Helper()
	base := t.TempDir()
	dbPath := filepath.Join(base, "tenon.db")
	backupDir := filepath.Join(base, "backups")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	// 造一张业务表和一张用户表，校验备份元信息里的表与用户数统计
	if err := db.Exec("CREATE TABLE sys_user (id TEXT PRIMARY KEY, username TEXT)").Error; err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	if err := db.Exec("INSERT INTO sys_user (id, username) VALUES ('u1','alice'),('u2','bob')").Error; err != nil {
		t.Fatalf("写入用户失败: %v", err)
	}
	if err := db.Exec("CREATE TABLE t_item (id TEXT PRIMARY KEY)").Error; err != nil {
		t.Fatalf("建表失败: %v", err)
	}

	cfg := config.Backup{Dir: backupDir, Retain: 5}
	dbCfg := config.DB{Driver: "sqlite", DSN: dbPath}
	svc := backup.NewService(db, cfg, dbCfg, config.Storage{}, zap.NewNop())
	return &maintenanceEnv{
		handler:   NewHandler(svc, nil, "legacy"),
		db:        db,
		backupDir: backupDir,
	}
}

func nameParams(name string) gin.Params {
	return gin.Params{{Key: "name", Value: name}}
}

func TestBackupLifecycleHandlers(t *testing.T) {
	env := newMaintenanceEnv(t)
	h := env.handler

	// 初始为空列表
	w, resp := apitest.Call(t, h.Backups, http.MethodGet, "/maintenance/backups", "", nil)
	apitest.Expect(t, w, resp, http.StatusOK)
	var list []backup.File
	apitest.Decode(t, resp, &list)
	if len(list) != 0 {
		t.Fatalf("初始备份列表应为空，实际 %d", len(list))
	}

	// 立即备份：返回元信息并落盘
	w, resp = apitest.Call(t, h.CreateBackup, http.MethodPost, "/maintenance/backups", "", nil)
	apitest.Expect(t, w, resp, http.StatusOK)
	var meta backup.Meta
	apitest.Decode(t, resp, &meta)
	if meta.Name == "" || meta.Driver != "sqlite" || meta.SHA256 == "" {
		t.Fatalf("备份元信息错误: %+v", meta)
	}
	if meta.UserCount != 2 || len(meta.Tables) < 2 {
		t.Fatalf("应统计出用户数与表清单: users=%d tables=%v", meta.UserCount, meta.Tables)
	}
	if _, err := os.Stat(filepath.Join(env.backupDir, meta.Name)); err != nil {
		t.Fatalf("备份文件未落盘: %v", err)
	}

	// 列表能读到刚生成的备份，且元信息已匹配
	w, resp = apitest.Call(t, h.Backups, http.MethodGet, "/maintenance/backups", "", nil)
	apitest.Expect(t, w, resp, http.StatusOK)
	list = nil
	apitest.Decode(t, resp, &list)
	if len(list) != 1 || list[0].Name != meta.Name || !list[0].Verified || list[0].Driver != "sqlite" {
		t.Fatalf("备份列表内容错误: %+v", list)
	}

	// 元信息：存在返回 200，不存在映射为 404
	w, resp = apitest.Call(t, h.BackupMeta, http.MethodGet, "/maintenance/backups/"+meta.Name+"/meta", "", nameParams(meta.Name))
	apitest.Expect(t, w, resp, http.StatusOK)
	w, resp = apitest.Call(t, h.BackupMeta, http.MethodGet, "/maintenance/backups/ghost/meta", "", nameParams("ghost"))
	apitest.Expect(t, w, resp, http.StatusNotFound)

	// 下载：附件响应，内容与磁盘文件一致
	w, resp = apitest.Call(t, h.DownloadBackup, http.MethodGet, "/maintenance/backups/"+meta.Name+"/download", "", nameParams(meta.Name))
	apitest.Expect(t, w, resp, http.StatusOK)
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, meta.Name) {
		t.Fatalf("下载应带附件文件名: %q", cd)
	}
	disk, _ := os.ReadFile(filepath.Join(env.backupDir, meta.Name))
	if int64(w.Body.Len()) != int64(len(disk)) || w.Body.Len() == 0 {
		t.Fatalf("下载内容大小不符: body=%d disk=%d", w.Body.Len(), len(disk))
	}
	w, resp = apitest.Call(t, h.DownloadBackup, http.MethodGet, "/maintenance/backups/ghost/download", "", nameParams("ghost"))
	apitest.Expect(t, w, resp, http.StatusNotFound)

	// 校验：完整性与哈希匹配
	w, resp = apitest.Call(t, h.VerifyBackup, http.MethodPost, "/maintenance/backups/"+meta.Name+"/verify", "", nameParams(meta.Name))
	apitest.Expect(t, w, resp, http.StatusOK)
	var vr backup.VerifyResult
	apitest.Decode(t, resp, &vr)
	if vr.Integrity != "ok" || !vr.MetaMatched || vr.UserCount != 2 {
		t.Fatalf("校验结果错误: %+v", vr)
	}
	w, resp = apitest.Call(t, h.VerifyBackup, http.MethodPost, "/maintenance/backups/ghost/verify", "", nameParams("ghost"))
	apitest.Expect(t, w, resp, http.StatusBadRequest)

	// 保留策略演练：只返回计划，不删文件
	w, resp = apitest.Call(t, h.PrunePlan, http.MethodGet, "/maintenance/prune-plan", "", nil)
	apitest.Expect(t, w, resp, http.StatusOK)
	var plan backup.PruneResult
	apitest.Decode(t, resp, &plan)
	if !plan.DryRun || len(plan.Keep) != 1 || plan.Keep[0] != meta.Name || len(plan.Remove) != 0 {
		t.Fatalf("保留计划错误: %+v", plan)
	}

	// 恢复演练：dry_run=1 返回离线计划；未开启 allow_restore 的真恢复被拒
	w, resp = apitest.Call(t, h.RestoreBackup, http.MethodPost, "/maintenance/backups/"+meta.Name+"/restore?dry_run=1", "", nameParams(meta.Name))
	apitest.Expect(t, w, resp, http.StatusOK)
	var restore backup.RestoreResult
	apitest.Decode(t, resp, &restore)
	if restore.Mode != "offline" || !restore.DryRun || len(restore.Plan) == 0 {
		t.Fatalf("恢复演练结果错误: %+v", restore)
	}
	w, resp = apitest.Call(t, h.RestoreBackup, http.MethodPost, "/maintenance/backups/"+meta.Name+"/restore", "", nameParams(meta.Name))
	apitest.Expect(t, w, resp, http.StatusBadRequest)

	// 删除：第一次成功，第二次 404
	w, resp = apitest.Call(t, h.DeleteBackup, http.MethodDelete, "/maintenance/backups/"+meta.Name, "", nameParams(meta.Name))
	apitest.Expect(t, w, resp, http.StatusOK)
	w, resp = apitest.Call(t, h.DeleteBackup, http.MethodDelete, "/maintenance/backups/"+meta.Name, "", nameParams(meta.Name))
	apitest.Expect(t, w, resp, http.StatusNotFound)
}

func TestBackupFailurePathsReturn500(t *testing.T) {
	// 用普通文件占住“备份目录”，ensureDir 必失败
	occupied := filepath.Join(t.TempDir(), "occupied")
	if err := os.WriteFile(occupied, nil, 0o600); err != nil {
		t.Fatalf("写占位文件失败: %v", err)
	}
	cfg := config.Backup{Dir: occupied}
	svc := backup.NewService(nil, cfg, config.DB{Driver: "sqlite"}, config.Storage{}, zap.NewNop())
	h := NewHandler(svc, nil, "legacy")

	w, resp := apitest.Call(t, h.Backups, http.MethodGet, "/maintenance/backups", "", nil)
	apitest.Expect(t, w, resp, http.StatusInternalServerError)
	w, resp = apitest.Call(t, h.CreateBackup, http.MethodPost, "/maintenance/backups", "", nil)
	apitest.Expect(t, w, resp, http.StatusInternalServerError)
	w, resp = apitest.Call(t, h.PrunePlan, http.MethodGet, "/maintenance/prune-plan", "", nil)
	apitest.Expect(t, w, resp, http.StatusInternalServerError)
}

func TestMigrationHandlersWhenDisabled(t *testing.T) {
	env := newMaintenanceEnv(t)
	h := env.handler

	w, resp := apitest.Call(t, h.MigrationStatus, http.MethodGet, "/maintenance/migrations", "", nil)
	apitest.Expect(t, w, resp, http.StatusOK)
	var out struct {
		Mode    string `json:"mode"`
		Enabled bool   `json:"enabled"`
	}
	apitest.Decode(t, resp, &out)
	if out.Enabled || out.Mode != "legacy" {
		t.Fatalf("未启用版本化迁移时状态错误: %+v", out)
	}
	w, resp = apitest.Call(t, h.MigrateUp, http.MethodPost, "/maintenance/migrations/up", "", nil)
	apitest.Expect(t, w, resp, http.StatusBadRequest)
	w, resp = apitest.Call(t, h.MigrateDown, http.MethodPost, "/maintenance/migrations/down", "", nil)
	apitest.Expect(t, w, resp, http.StatusBadRequest)
}

func TestMigrationHandlersWithRunner(t *testing.T) {
	env := newMaintenanceEnv(t)

	// 不支持的驱动：状态与升级/回滚都应兜底为 500，不把底层错误直接暴露
	bad, err := migrate.New(env.db, config.Migration{TableName: "t_bad_versions"}, "oracle", zap.NewNop(), nil)
	if err != nil {
		t.Fatalf("构造 Runner 失败: %v", err)
	}
	hBad := NewHandler(env.handler.backup, bad, "versioned")
	w, resp := apitest.Call(t, hBad.MigrationStatus, http.MethodGet, "/maintenance/migrations", "", nil)
	apitest.Expect(t, w, resp, http.StatusInternalServerError)
	w, resp = apitest.Call(t, hBad.MigrateUp, http.MethodPost, "/maintenance/migrations/up", "", nil)
	apitest.Expect(t, w, resp, http.StatusInternalServerError)
	w, resp = apitest.Call(t, hBad.MigrateDown, http.MethodPost, "/maintenance/migrations/down", "", nil)
	apitest.Expect(t, w, resp, http.StatusInternalServerError)

	// SQLite：状态可读（空库尚未应用任何版本）
	runner, err := migrate.New(env.db, config.Migration{TableName: "t_schema_versions"}, "sqlite", zap.NewNop(), nil)
	if err != nil {
		t.Fatalf("构造 Runner 失败: %v", err)
	}
	h := NewHandler(env.handler.backup, runner, "versioned")
	w, resp = apitest.Call(t, h.MigrationStatus, http.MethodGet, "/maintenance/migrations", "", nil)
	apitest.Expect(t, w, resp, http.StatusOK)
	var st struct {
		Enabled bool                 `json:"enabled"`
		Status  migrate.StatusResult `json:"status"`
	}
	if err := json.Unmarshal(resp.Data, &st); err != nil {
		t.Fatalf("解析迁移状态失败: %v", err)
	}
	if !st.Enabled || st.Status.Driver != "sqlite" || st.Status.Latest == 0 {
		t.Fatalf("迁移状态内容错误: %+v", st)
	}
	// 未应用任何版本时 current 应为 0、pending 为全部版本数
	if st.Status.Current != 0 || st.Status.Pending != len(st.Status.Versions) {
		t.Fatalf("空库迁移状态不符: current=%d pending=%d versions=%d",
			st.Status.Current, st.Status.Pending, len(st.Status.Versions))
	}

	// 空模型列表下直接升级会因缺少业务表在中间版本失败：入口必须兜底成 500，
	// 且只回通用文案，不把 SQL 错误暴露给前端
	w, resp = apitest.Call(t, h.MigrateUp, http.MethodPost, "/maintenance/migrations/up", "", nil)
	apitest.Expect(t, w, resp, http.StatusInternalServerError)
	if resp.Code != 50000 || resp.Message != "服务内部错误，请联系管理员" {
		t.Fatalf("迁移失败应统一兜底文案: %+v", resp)
	}
}
