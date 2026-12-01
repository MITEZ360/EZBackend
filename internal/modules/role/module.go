package role

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:       "github.com/MITEZ360/tenon/internal/modules/role",
		Name:      "role",
		Label:     "角色权限",
		Desc:      "角色与菜单授权关系",
		DependsOn: []string{"menu"},
		Menus: []modulekit.Menu{
			modulekit.DirSystem,
			{ID: "m_role", Parent: "m_system", Name: "角色管理", Type: model.MenuPage, Path: "/system/role",
				Icon: "shield", Perm: "system:role:list", Sort: 2},
			{ID: "m_role_add", Parent: "m_role", Name: "新增角色", Type: model.MenuButton, Perm: "system:role:create"},
			{ID: "m_role_edit", Parent: "m_role", Name: "编辑角色", Type: model.MenuButton, Perm: "system:role:update"},
			{ID: "m_role_del", Parent: "m_role", Name: "删除角色", Type: model.MenuButton, Perm: "system:role:delete"},
			{ID: "m_role_perm", Parent: "m_role", Name: "分配权限", Type: model.MenuButton, Perm: "system:role:assign"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	h := NewHandler(NewService(c.DB, c.Authz))
	c.Authed(func(g *routekit.Router) {
		g.GET("/roles", routekit.PermLocked("system:role:list"), h.List)
		g.POST("/roles", routekit.PermLocked("system:role:create"), h.Create)
		g.GET("/roles/:id", routekit.PermLocked("system:role:list"), h.Get)
		g.PUT("/roles/:id", routekit.PermLocked("system:role:update"), h.Update)
		g.DELETE("/roles/:id", routekit.PermLocked("system:role:delete"), h.Delete)
		g.GET("/roles/:id/menus", routekit.PermLocked("system:role:list"), h.Menus)
		g.PUT("/roles/:id/menus", routekit.PermLocked("system:role:assign"), h.SetMenus)
		g.GET("/options/roles", routekit.Self(), h.All)
	})
	return nil
}
