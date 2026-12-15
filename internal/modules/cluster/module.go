package cluster

import (
	"context"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/cluster",
		Name:  "cluster",
		Label: "集群协同",
		Desc:  "节点登记、心跳、配置下发与重启指令；关闭后退化为单机",
		// 配置下发指令直接调用配置中心的热加载，缺了它指令无法执行。
		DependsOn: []string{"configcenter"},
		Models: []any{
			&model.ClusterNode{}, &model.ClusterCommand{}, &model.ClusterCommandTarget{},
		},
		Menus: []modulekit.Menu{
			modulekit.DirOps,
			{ID: "m_cluster", Parent: "m_ops", Name: "集群管理", Type: model.MenuPage, Path: "/ops/cluster",
				Icon: "cluster", Perm: "ops:cluster:view", Sort: 11},
			{ID: "m_cluster_operate", Parent: "m_cluster", Name: "节点运维", Type: model.MenuButton, Perm: "ops:cluster:operate"},
			// 危险操作依赖集群指令下发，节点模块关闭后单独留着没有意义。
			{ID: "m_danger", Parent: "m_ops", Name: "危险操作", Type: model.MenuPage, Path: "/ops/danger",
				Icon: "alert", Perm: "ops:danger:view", Sort: 12},
		},
		ConfigGroups: []modulekit.ConfigGroup{
			{Name: "cluster", Label: "集群", Desc: "多节点协同与心跳", Order: 100},
		},
		Configs: []modulekit.ConfigItem{
			{Key: "cluster.enabled", Group: "cluster", Name: "启用集群协同", Type: "bool",
				Desc: "节点通过共享数据库登记心跳并领取运维指令；SQLite 部署自动退化为单机", Default: "true", Restart: true},
			{Key: "cluster.advertise_addr", Group: "cluster", Name: "节点对外地址", Type: "string",
				Desc: "如 10.0.0.12:9000，用于在节点列表里区分机器；留空时显示 hostname:port", Default: "", Restart: true},
			{Key: "cluster.heartbeat", Group: "cluster", Name: "心跳间隔", Type: "duration",
				Desc: "节点上报存活状态的间隔，离线判定为其 3 倍", Default: "15s", Restart: true},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	cfgSvc, err := modulekit.Need[modulekit.ConfigRuntime](c, modulekit.TokenConfigRuntime)
	if err != nil {
		return err
	}
	svc := NewService(c.DB, c.Config, c.Log, cfgSvc, c.Restart)
	if err := svc.CheckSQLiteSingle(context.Background()); err != nil {
		return err
	}

	h := NewHandler(svc)
	c.Authed(func(g *routekit.Router) {
		g.GET("/ops/cluster/nodes", routekit.Perm("ops:cluster:view"), h.Nodes)
		g.POST("/ops/cluster/dispatch", routekit.Perm("ops:cluster:operate"), h.Dispatch)
		g.GET("/ops/cluster/commands", routekit.Perm("ops:cluster:view"), h.Commands)
	})

	// 心跳循环随模块存在：模块被裁掉时这两个回调根本不会注册。
	c.OnStart(func(ctx context.Context) error {
		svc.Start(ctx)
		return nil
	})
	c.OnStop(svc.Close)
	return nil
}
