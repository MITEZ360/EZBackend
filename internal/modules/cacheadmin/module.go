package cacheadmin

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/cacheadmin",
		Name:  "cacheadmin",
		Label: "缓存管理",
		Desc:  "缓存键浏览与按前缀清理",
		Menus: []modulekit.Menu{
			modulekit.DirOps,
			{ID: "m_cache", Parent: "m_ops", Name: "缓存管理", Type: model.MenuPage, Path: "/ops/cache",
				Icon: "cache", Perm: "ops:cache:list", Sort: 9},
			{ID: "m_cache_delete", Parent: "m_cache", Name: "删除缓存键", Type: model.MenuButton, Perm: "ops:cache:delete"},
			{ID: "m_cache_flush", Parent: "m_cache", Name: "清空缓存", Type: model.MenuButton, Perm: "ops:cache:flush"},
		},
		Setup: setup,
	})
}

func setup(c *modulekit.Context) error {
	h := NewHandler(NewService(c.Cache))
	c.Authed(func(g *routekit.Router) {
		g.GET("/cache/overview", routekit.Perm("ops:cache:list"), h.Overview)
		g.GET("/cache/keys", routekit.Perm("ops:cache:list"), h.Keys)
		g.DELETE("/cache/keys", routekit.Perm("ops:cache:delete"), h.Delete)
		g.POST("/cache/flush", routekit.Perm("ops:cache:flush"), h.Flush)
	})
	return nil
}
