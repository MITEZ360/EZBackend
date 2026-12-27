package file

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:    "github.com/MITEZ360/tenon/internal/modules/file",
		Name:   "file",
		Label:  "文件管理",
		Desc:   "上传记录浏览与清理",
		Models: []any{&model.File{}},
		Menus: []modulekit.Menu{
			modulekit.DirOps,
			{ID: "m_file", Parent: "m_ops", Name: "文件管理", Type: model.MenuPage, Path: "/ops/file",
				Icon: "folder", Perm: "ops:file:list", Sort: 2},
			{ID: "m_file_upload", Parent: "m_file", Name: "上传文件", Type: model.MenuButton, Perm: "ops:file:upload"},
			{ID: "m_file_del", Parent: "m_file", Name: "删除文件", Type: model.MenuButton, Perm: "ops:file:delete"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	svc := NewService(c.DB, c.Config, c.Storage, c.Log)
	c.Provide(modulekit.TokenFileStats, svc)
	h := NewHandler(svc)
	c.Authed(func(g *routekit.Router) {
		g.POST("/files", routekit.Perm("ops:file:upload"), h.Upload)
		g.GET("/files", routekit.Perm("ops:file:list"), h.List)
		g.GET("/files/:id/download", routekit.Perm("ops:file:list"), h.Download)
		g.DELETE("/files/:id", routekit.Perm("ops:file:delete"), h.Delete)
	})
	return nil
}
