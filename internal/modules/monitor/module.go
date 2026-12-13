package monitor

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/monitor",
		Name:  "monitor",
		Label: "系统监控",
		Desc:  "运行时指标与健康检查面板",
		Menus: []modulekit.Menu{
			modulekit.DirOps,
			{ID: "m_monitor", Parent: "m_ops", Name: "服务监控", Type: model.MenuPage, Path: "/ops/monitor",
				Icon: "activity", Perm: "ops:monitor:view", Sort: 6},
			{ID: "m_monitor_restart", Parent: "m_monitor", Name: "重启服务", Type: model.MenuButton, Perm: "ops:monitor:restart"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	routes := func() []RouteInfo {
		if c.Routes == nil {
			return nil
		}
		src := c.Routes()
		out := make([]RouteInfo, 0, len(src))
		for _, r := range src {
			out = append(out, RouteInfo{Method: r.Method, Path: r.Path})
		}
		return out
	}
	h := NewHandler(NewService(c.DB, c.Cache, c.Config, routes, c.Restart))
	c.Authed(func(g *routekit.Router) {
		g.GET("/monitor/system", routekit.Perm("ops:monitor:view"), h.System)
		g.GET("/monitor/overview", routekit.Perm("ops:monitor:view"), h.Overview)
		g.GET("/monitor/routes", routekit.Perm("ops:monitor:view"), h.Routes)
		g.POST("/monitor/restart", routekit.Perm("ops:monitor:restart"), h.Restart)
	})

	// 前端埋点：匿名接收。登录页白屏也要能上报，要求登录等于把最需要
	// 的那类错误挡在门外。因此它是公开写入口——由 SensitiveRateLimit
	// 单独限流，handler 内再限制批量大小与字段长度。
	//
	// 挂在 public 组而不是 Open 组：Open 组的存在前提是 apikey 模块（没有密钥
	// 能力就没有"机器调用"这回事），而 base / gov 发行版不带 apikey——埋点会
	// 整组消失，前端一直往 404 上报且没有任何提示。埋点是前端对后端的调用，
	// 不是程序对程序，语义上属于 public。
	c.Public(func(g *routekit.Router) {
		g.POST("/frontend/events", routekit.PublicWrite("前端埋点上报（错误 / 访问 / Web Vitals），匿名可调"), h.ReceiveFrontendEvents)
	})
	return nil
}
