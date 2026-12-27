package dashboard

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/dashboard",
		Name:  "dashboard",
		Label: "工作台",
		Desc:  "首页看板：统计卡片与趋势图",
		Menus: []modulekit.Menu{
			{ID: "m_dashboard", Name: "仪表盘", Type: model.MenuPage, Path: "/dashboard",
				Icon: "dashboard", Perm: "dashboard:view", Sort: 1,
				// 普通角色也有首页入口，否则登录后落在空白页。
				Roles: []string{"r_user"}},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	svc := NewService(c.DB, c.Cache)
	// 可选统计契约：有对应模块就接入，没有就按 0 展示，不在本包直查别家表。
	c.After(func(ctx *modulekit.Context) error {
		files, _ := ctx.Lookup(modulekit.TokenFileStats).(modulekit.FileStats)
		audit, _ := ctx.Lookup(modulekit.TokenAuditStats).(modulekit.AuditStats)
		svc.UseStatsProviders(files, audit)
		return nil
	})
	h := NewHandler(svc)
	c.Authed(func(g *routekit.Router) {
		g.GET("/dashboard/overview", routekit.Perm("dashboard:view"), h.Overview)
	})
	return nil
}
