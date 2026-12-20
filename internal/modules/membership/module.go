package membership

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:       "github.com/MITEZ360/tenon/internal/modules/membership",
		Name:      "membership",
		Label:     "会员等级",
		Desc:      "会员等级、权益定义与用户开通/续费",
		DependsOn: []string{"user"},
		Models:    []any{&model.MembershipLevel{}},
		Menus: []modulekit.Menu{
			modulekit.DirSystem,
			{ID: "m_membership", Parent: "m_system", Name: "会员等级", Type: model.MenuPage, Path: "/system/membership",
				Icon: "trophy", Perm: "system:membership:list", Sort: 9},
			{ID: "m_membership_add", Parent: "m_membership", Name: "新增等级", Type: model.MenuButton, Perm: "system:membership:create"},
			{ID: "m_membership_edit", Parent: "m_membership", Name: "编辑等级", Type: model.MenuButton, Perm: "system:membership:update"},
			{ID: "m_membership_del", Parent: "m_membership", Name: "删除等级", Type: model.MenuButton, Perm: "system:membership:delete"},
		},
		Setup: setup,
		Sync:  Sync,
	})
}

// setup 会员体系。
//
// 等级目录与「我的会员」对所有登录用户开放：个人中心需要展示自己的等级与权益，
// 以及在售等级对比；等级增删改与开通会员则需对应权限点。
func setup(c *modulekit.Context) error {
	svc := NewService(c.DB, c.Log)
	// 用户管理用它补齐列表里的等级列；未启用本模块时该能力缺失，用户管理照常工作。
	c.Provide(modulekit.TokenMembership, svc)
	// 发放契约：订单类模块在同一事务里开通会员，不需要 import 本包。
	c.Provide(modulekit.TokenMemberGrant, Grantor{svc})

	h := NewHandler(svc)
	c.Authed(func(g *routekit.Router) {
		g.GET("/membership/me", routekit.Self(), h.Me)
		g.GET("/membership/catalog", routekit.Self(), h.Catalog)

		g.GET("/membership/levels", routekit.Perm("system:membership:list"), h.List)
		g.POST("/membership/levels", routekit.Perm("system:membership:create"), h.Create)
		g.PUT("/membership/levels/:id", routekit.Perm("system:membership:update"), h.Update)
		g.DELETE("/membership/levels/:id", routekit.Perm("system:membership:delete"), h.Delete)

		g.PUT("/users/:id/membership", routekit.Perm("system:user:grant-membership"), h.Grant)
		g.DELETE("/users/:id/membership", routekit.Perm("system:user:grant-membership"), h.Revoke)
	})
	return nil
}
