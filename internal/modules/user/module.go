package user

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:       "github.com/MITEZ360/tenon/internal/modules/user",
		Name:      "user",
		Label:     "用户管理",
		Desc:      "用户增删改查、角色分配、会话与重置密码",
		DependsOn: []string{"role", "dept", "auth"},
		Menus: []modulekit.Menu{
			modulekit.DirSystem,
			{ID: "m_user", Parent: "m_system", Name: "用户管理", Type: model.MenuPage, Path: "/system/user",
				Icon: "users", Perm: "system:user:list", Sort: 1},
			{ID: "m_user_add", Parent: "m_user", Name: "新增用户", Type: model.MenuButton, Perm: "system:user:create"},
			{ID: "m_user_edit", Parent: "m_user", Name: "编辑用户", Type: model.MenuButton, Perm: "system:user:update"},
			{ID: "m_user_del", Parent: "m_user", Name: "删除用户", Type: model.MenuButton, Perm: "system:user:delete"},
			{ID: "m_user_reset", Parent: "m_user", Name: "重置密码", Type: model.MenuButton, Perm: "system:user:reset"},
			{ID: "m_user_totp", Parent: "m_user", Name: "重置两步验证", Type: model.MenuButton, Perm: "system:user:reset-totp"},
			{ID: "m_user_member", Parent: "m_user", Name: "设置会员", Type: model.MenuButton, Perm: "system:user:grant-membership"},
			{ID: "m_user_export", Parent: "m_user", Name: "导出用户", Type: model.MenuButton, Perm: "system:user:export"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	// 会话作废必须走认证模块：缓存由它持有，本模块直接改库会留下旧令牌。
	sessions, err := modulekit.Need[modulekit.SessionAdmin](c, modulekit.TokenSessionAdmin)
	if err != nil {
		return err
	}
	svc := NewService(c.DB, c.Config, c.Log, c.Authz, nil)
	svc.SetSessions(sessions)
	// 会员模块的装配顺序不在本模块的控制范围内，等全部模块就绪后再接进来。
	// 未启用会员模块时保持 nil，用户列表不展示等级，其余功能不受影响。
	c.After(func(c *modulekit.Context) error {
		if mem, ok := c.Lookup(modulekit.TokenMembership).(MembershipFiller); ok {
			svc.SetMembershipFiller(mem)
		}
		return nil
	})

	h := NewHandler(svc)
	c.Authed(func(g *routekit.Router) {
		g.GET("/users", routekit.PermLocked("system:user:list"), h.List)
		g.POST("/users", routekit.PermLocked("system:user:create"), h.Create)
		g.GET("/users/:id", routekit.PermLocked("system:user:list"), h.Get)
		g.PUT("/users/:id", routekit.PermLocked("system:user:update"), h.Update)
		g.DELETE("/users/:id", routekit.PermLocked("system:user:delete"), h.Delete)
		g.PUT("/users/:id/status", routekit.PermLocked("system:user:update"), h.SetStatus)
		g.PUT("/users/:id/password", routekit.PermLocked("system:user:reset"), h.ResetPassword)
		g.DELETE("/users/:id/totp", routekit.PermLocked("system:user:reset-totp"), h.ResetTOTP)
		g.PUT("/users/:id/roles", routekit.PermLocked("system:user:update"), h.SetRoles)
		g.GET("/options/users", routekit.PermLocked("system:user:list"), h.Options)
		g.GET("/exports/users", routekit.PermLocked("system:user:export"), h.Export)
		g.POST("/users/batch-delete", routekit.PermLocked("system:user:delete"), h.BatchDelete)
		g.GET("/imports/users/template", routekit.PermLocked("system:user:create"), h.ImportTemplate)
		g.POST("/imports/users", routekit.PermLocked("system:user:create"), h.Import)
	})
	return nil
}
