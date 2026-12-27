// Package system 提供字典、参数、公告与环境标识四块基础能力。
//
// 这四块都声明为独立模块：字典与参数被登录页、表单等公开页面依赖，公告被
// 消息模块依赖，环境标识被控制台页头依赖，但它们各自有独立的管理页面，可以
// 按需裁剪（四者均为常驻，因此实际不会被裁掉，声明成独立模块是为了让依赖
// 关系与开关规则保持完整）。
package system

import (
	"context"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:  "github.com/MITEZ360/tenon/internal/modules/system",
		Name: "dict", Label: "数据字典", AlwaysOn: true,
		Desc: "下拉选项等字典数据，多处表单依赖，不可关闭",
		Menus: []modulekit.Menu{
			modulekit.DirSystem,
			{ID: "m_dict", Parent: "m_system", Name: "字典管理", Type: model.MenuPage, Path: "/system/dict",
				Icon: "book", Perm: "system:dict:list", Sort: 5},
			{ID: "m_dict_add", Parent: "m_dict", Name: "新增字典", Type: model.MenuButton, Perm: "system:dict:create"},
			{ID: "m_dict_edit", Parent: "m_dict", Name: "编辑字典", Type: model.MenuButton, Perm: "system:dict:update"},
			{ID: "m_dict_del", Parent: "m_dict", Name: "删除字典", Type: model.MenuButton, Perm: "system:dict:delete"},
		},
		Setup: setupDict,
	})

	modulekit.Register(modulekit.Spec{
		Pkg:  "github.com/MITEZ360/tenon/internal/modules/system",
		Name: "config", Label: "公开配置", AlwaysOn: true,
		Desc: "前端启动时读取的站点配置与开关，不可关闭",
		Menus: []modulekit.Menu{
			modulekit.DirSystem,
			{ID: "m_config", Parent: "m_system", Name: "参数配置", Type: model.MenuPage, Path: "/system/config",
				Icon: "sliders", Perm: "system:config:list", Sort: 6},
			{ID: "m_config_edit", Parent: "m_config", Name: "修改参数", Type: model.MenuButton, Perm: "system:config:update"},
		},
		Setup: setupConfig,
	})

	modulekit.Register(modulekit.Spec{
		Pkg:  "github.com/MITEZ360/tenon/internal/modules/system",
		Name: "notice", Label: "站内公告", AlwaysOn: true,
		Desc: "公告读取接口，消息模块依赖，不可关闭",
		Menus: []modulekit.Menu{
			modulekit.DirSystem,
			{ID: "m_notice", Parent: "m_system", Name: "通知公告", Type: model.MenuPage, Path: "/system/notice",
				Icon: "bell", Perm: "system:notice:list", Sort: 7},
			{ID: "m_notice_add", Parent: "m_notice", Name: "发布公告", Type: model.MenuButton, Perm: "system:notice:create"},
			{ID: "m_notice_edit", Parent: "m_notice", Name: "编辑公告", Type: model.MenuButton, Perm: "system:notice:update"},
			{ID: "m_notice_del", Parent: "m_notice", Name: "删除公告", Type: model.MenuButton, Perm: "system:notice:delete"},
		},
		Setup: setupNotice,
	})

	modulekit.Register(modulekit.Spec{
		Pkg:  "github.com/MITEZ360/tenon/internal/modules/system",
		Name: "environment", Label: "环境设置", AlwaysOn: true,
		Desc: "多环境跳转清单与本环境标识（名称/地址/主题色），页头切换依赖，不可关闭",
		Models: []any{
			&model.SysEnvironment{},
		},
		Menus: []modulekit.Menu{
			modulekit.DirSystem,
			{ID: "m_env", Parent: "m_system", Name: "环境设置", Type: model.MenuPage, Path: "/system/environment",
				Icon: "wifi", Perm: "system:env:list", Sort: 8},
			{ID: "m_env_add", Parent: "m_env", Name: "新增环境", Type: model.MenuButton, Perm: "system:env:create"},
			{ID: "m_env_edit", Parent: "m_env", Name: "编辑环境", Type: model.MenuButton, Perm: "system:env:update"},
			{ID: "m_env_del", Parent: "m_env", Name: "删除环境", Type: model.MenuButton, Perm: "system:env:delete"},
		},
		Setup: setupEnvironment,
	})
}

func setupDict(c *modulekit.Context) error {
	h := NewDictHandler(NewDictService(c.DB, c.Cache))
	c.Public(func(g *routekit.Router) {
		g.GET("/public/dicts/:code", routekit.Anon("前端启动即需渲染状态、性别等枚举"), h.Data)
	})
	c.Authed(func(g *routekit.Router) {
		g.GET("/dicts/types", routekit.Perm("system:dict:list"), h.ListTypes)
		g.POST("/dicts/types", routekit.Perm("system:dict:create"), h.CreateType)
		g.PUT("/dicts/types/:id", routekit.Perm("system:dict:update"), h.UpdateType)
		g.DELETE("/dicts/types/:id", routekit.Perm("system:dict:delete"), h.DeleteType)
		g.GET("/dicts/types/:code/items", routekit.Perm("system:dict:list"), h.Items)
		g.POST("/dicts/items", routekit.Perm("system:dict:create"), h.CreateItem)
		g.PUT("/dicts/items/:id", routekit.Perm("system:dict:update"), h.UpdateItem)
		g.DELETE("/dicts/items/:id", routekit.Perm("system:dict:delete"), h.DeleteItem)
	})
	return nil
}

func setupConfig(c *modulekit.Context) error {
	svc := NewConfigService(c.DB, c.Cache, c.Config)
	if err := svc.EnsureBuiltins(context.Background()); err != nil {
		return err
	}
	// 供认证等模块读取系统参数（如个人资料自助修改开关），写入仍只走参数配置接口。
	c.Provide(modulekit.TokenSysConfig, svc)
	h := NewConfigHandler(svc)
	// 系统默认外观与参数同源：管理员统一配置，用户可在个人设置里覆盖
	th := NewThemeHandler(svc)
	// 运行期模块清单：前端在挂载前取一次，按实际启用集合决定页面与软调用。
	mh := NewModulesHandler(c.Modules, c.Product)
	c.Public(func(g *routekit.Router) {
		g.GET("/public/configs", routekit.Anon("登录页与全局静态配置"), h.Public)
		g.GET("/public/modules", routekit.Anon("前端按运行期启用集合裁剪页面与软调用"), mh.List)
	})
	c.Authed(func(g *routekit.Router) {
		g.GET("/configs", routekit.Perm("system:config:list"), h.List)
		g.POST("/configs", routekit.Perm("system:config:update"), h.Create)
		g.PUT("/configs/:id", routekit.Perm("system:config:update"), h.Update)
		g.DELETE("/configs/:id", routekit.Perm("system:config:update"), h.Delete)
		g.GET("/theme/default", routekit.Perm("system:config:list"), th.Get)
		g.PUT("/theme/default", routekit.Perm("system:config:update"), th.Save)
		g.DELETE("/theme/default", routekit.Perm("system:config:update"), th.Reset)
	})
	return nil
}

func setupNotice(c *modulekit.Context) error {
	svc := NewNoticeService(c.DB, nil, c.Log)
	// 站内信的投递能力来自消息模块；未启用时公告只做管理、不推送。
	c.After(func(c *modulekit.Context) error {
		if n, ok := c.Lookup(modulekit.TokenMessage).(NoticeNotifier); ok {
			svc.SetNotifier(n)
		}
		return nil
	})

	h := NewNoticeHandler(svc)
	c.Public(func(g *routekit.Router) {
		g.GET("/public/notices", routekit.Anon("登录页公告栏"), h.Latest)
	})
	c.Authed(func(g *routekit.Router) {
		g.GET("/notices", routekit.Perm("system:notice:list"), h.List)
		g.GET("/notices/:id", routekit.Perm("system:notice:list"), h.Get)
		g.POST("/notices", routekit.Perm("system:notice:create"), h.Create)
		g.PUT("/notices/:id", routekit.Perm("system:notice:update"), h.Update)
		g.DELETE("/notices/:id", routekit.Perm("system:notice:delete"), h.Delete)
	})
	return nil
}

func setupEnvironment(c *modulekit.Context) error {
	svc := NewEnvironmentService(c.DB, c.Config)
	// 清单只存在数据库里，配置里不再声明"有哪些环境"。启动只做一件事：
	// 确认"我是谁"（app.env 指向的那条标 current，协议与端口对齐到 server）。
	// 失败直接让装配失败——页头显示不出环境名，比启动失败更难排查。
	if err := svc.EnsureCurrent(context.Background()); err != nil {
		return err
	}
	h := NewEnvironmentHandler(svc)
	c.Public(func(g *routekit.Router) {
		g.GET("/public/environment", routekit.Anon("登录页需要显示当前环境标识与配色"), h.Public)
	})
	c.Authed(func(g *routekit.Router) {
		g.GET("/environments", routekit.Perm("system:env:list"), h.List)
		g.GET("/environments/switchable", routekit.Self(), h.Switchable)
		// 本机候选 IP：填本环境地址时给下拉用，避免让运维去命令行查 ifconfig
		g.GET("/environments/local-ips", routekit.Perm("system:env:update"), h.LocalIPs)
		g.POST("/environments", routekit.Perm("system:env:create"), h.Create)
		g.PUT("/environments/:id", routekit.Perm("system:env:update"), h.Update)
		g.DELETE("/environments/:id", routekit.Perm("system:env:delete"), h.Delete)
	})
	return nil
}
