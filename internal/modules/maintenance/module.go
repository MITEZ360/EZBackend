package maintenance

import (
	"context"
	"fmt"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/backup"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/maintenance",
		Name:  "maintenance",
		Label: "系统维护",
		Desc:  "服务信息、自检与基础运维动作",
		Menus: []modulekit.Menu{
			modulekit.DirOps,
			{ID: "m_maintenance", Parent: "m_ops", Name: "备份与迁移", Type: model.MenuPage, Path: "/ops/maintenance",
				Icon: "server", Perm: "ops:backup:list", Sort: 7},
			{ID: "m_maintenance_backup", Parent: "m_maintenance", Name: "立即备份", Type: model.MenuButton, Perm: "ops:backup:create"},
			{ID: "m_maintenance_restore", Parent: "m_maintenance", Name: "恢复与回滚", Type: model.MenuButton, Perm: "ops:backup:restore"},
			{ID: "m_maintenance_del", Parent: "m_maintenance", Name: "删除备份", Type: model.MenuButton, Perm: "ops:backup:delete"},
		},
		Jobs: []modulekit.Job{
			{Name: "数据库备份", Cron: "0 2 * * *", Handler: "db.backup", Params: `{}`,
				Remark: "每天 02:00 生成数据库快照，按 backup.retain 保留最近 N 份；backup.enabled=false 时跳过"},
		},
		ConfigGroups: []modulekit.ConfigGroup{
			{Name: "backup", Label: "备份", Desc: "定时备份开关与保留策略", Order: 90},
		},
		Configs: []modulekit.ConfigItem{
			{Key: "backup.enabled", Group: "backup", Name: "启用定时备份", Type: "bool",
				Desc: "关闭后 db.backup 任务会跳过执行", Default: "true", Restart: true},
			{Key: "backup.retain", Group: "backup", Name: "备份保留份数", Type: "int",
				Desc: "未启用分档保留时按最近 N 份清理", Default: "7", Restart: true, Min: modulekit.Num(1)},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	svc := backup.NewService(c.DB, c.Config.Backup, c.Config.DB, c.Config.Storage, c.Log)
	h := NewHandler(svc, c.Migration, c.MigrationMode)

	c.Authed(func(g *routekit.Router) {
		g.GET("/maintenance/backups", routekit.Perm("ops:backup:list"), h.Backups)
		g.POST("/maintenance/backups", routekit.Perm("ops:backup:create"), h.CreateBackup)
		g.GET("/maintenance/backups/:name/meta", routekit.Perm("ops:backup:list"), h.BackupMeta)
		g.GET("/maintenance/backups/:name/download", routekit.Perm("ops:backup:list"), h.DownloadBackup)
		g.POST("/maintenance/backups/:name/verify", routekit.Perm("ops:backup:list"), h.VerifyBackup)
		g.POST("/maintenance/backups/:name/restore", routekit.Perm("ops:backup:restore"), h.RestoreBackup)
		g.DELETE("/maintenance/backups/:name", routekit.Perm("ops:backup:delete"), h.DeleteBackup)
		g.GET("/maintenance/prune-plan", routekit.Perm("ops:backup:list"), h.PrunePlan)

		g.GET("/maintenance/migrations", routekit.Perm("ops:backup:list"), h.MigrationStatus)
		g.POST("/maintenance/migrations/up", routekit.Perm("ops:backup:restore"), h.MigrateUp)
		g.POST("/maintenance/migrations/down", routekit.Perm("ops:backup:restore"), h.MigrateDown)
	})

	c.Job("db.backup", func(ctx context.Context, _ map[string]any) (string, error) {
		if !c.Config.Backup.Enabled {
			return "备份已在配置中关闭（backup.enabled=false），跳过", nil
		}
		meta, err := svc.Backup(ctx)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("已生成备份 %s（%d 字节）", meta.Name, meta.Size), nil
	})
	return nil
}
