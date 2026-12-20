package news

import (
	"context"
	"fmt"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:       "github.com/MITEZ360/tenon/internal/modules/news",
		Name:      "news",
		Label:     "资讯聚合",
		Desc:      "资讯源、分类、文章推送与检索、上下架、滚动清理；支持会员高级内容控制",
		DependsOn: []string{"apikey", "job"},
		Models:    []any{&model.NewsSource{}, &model.NewsCategory{}, &model.NewsArticle{}},
		Menus: []modulekit.Menu{
			// 资讯中心是模块私有目录：模块被裁掉后目录与页面一起消失。
			{ID: "m_content", Name: "资讯中心", Type: model.MenuDir, Path: "/content", Icon: "news", Sort: 5},
			{ID: "m_news", Parent: "m_content", Name: "资讯列表", Type: model.MenuPage, Path: "/content/news",
				Icon: "file-text", Perm: "content:news:list", Sort: 1},
			{ID: "m_news_view", Parent: "m_news", Name: "查看资讯", Type: model.MenuButton, Perm: "content:news:view"},
			// 编辑与上下架共用一个权限点：两者都是日常运营动作，且都可撤销。
			// 删除单独一个，因为它不可恢复。
			{ID: "m_news_edit", Parent: "m_news", Name: "编辑资讯", Type: model.MenuButton, Perm: "content:news:edit"},
			{ID: "m_news_del", Parent: "m_news", Name: "删除资讯", Type: model.MenuButton, Perm: "content:news:delete"},
			{ID: "m_news_cleanup", Parent: "m_news", Name: "手动清理", Type: model.MenuButton, Perm: "content:news:cleanup"},
			// 开放接口的两个 scope 也登记成权限点：签发 API 密钥时只能用
			// 自己已获得的权限，否则"密钥 scope"会绕过 RBAC 变成后门。
			{ID: "m_news_api_read", Parent: "m_news", Name: "开放读接口", Type: model.MenuButton, Perm: "news:read"},
			{ID: "m_news_api_ingest", Parent: "m_news", Name: "开放推送接口", Type: model.MenuButton, Perm: "news:ingest"},
			{ID: "m_news_source", Parent: "m_content", Name: "数据源", Type: model.MenuPage, Path: "/content/source",
				Icon: "server", Perm: "content:news:list", Sort: 2},
			{ID: "m_news_source_edit", Parent: "m_news_source", Name: "维护数据源", Type: model.MenuButton, Perm: "content:news:source"},
			{ID: "m_news_category", Parent: "m_content", Name: "资讯分类", Type: model.MenuPage, Path: "/content/category",
				Icon: "grid", Perm: "content:news:list", Sort: 3},
			{ID: "m_news_category_edit", Parent: "m_news_category", Name: "维护分类", Type: model.MenuButton, Perm: "content:news:category"},
		},
		Jobs: []modulekit.Job{
			{Name: "清理过期资讯", Cron: "15 * * * *", Handler: "news.cleanup", Params: `{}`,
				Remark: "每小时清理超过 news.retention_days 的资讯；任务参数可单独覆盖天数"},
		},
		ConfigGroups: []modulekit.ConfigGroup{
			{Name: "news", Label: "资讯", Desc: "资讯保留窗口与会员高级内容控制", Order: 80},
		},
		Configs: []modulekit.ConfigItem{
			{Key: "news.retention_days", Group: "news", Name: "资讯保留天数", Type: "int",
				Desc: "超期资讯由清理任务物理删除，0 表示使用任务参数", Default: "7", Restart: true, Min: modulekit.Num(0)},
			{Key: "news.premium", Group: "news", Name: "高级内容会员控制", Type: "bool",
				Desc:    "开启后带 premium 标记的资讯详情需登录且拥有 news.premium 会员权益；列表仍可浏览摘要",
				Default: "false", Hot: true},
			{Key: "news.free_window_days", Group: "news", Name: "非会员历史窗口（天）", Type: "int",
				Desc:    "开启高级内容控制后，非会员只能读取最近 N 天的资讯；0 表示不限制（与保留期一致），会员始终可见完整保留期",
				Default: "0", Hot: true, Min: modulekit.Num(0)},
		},
		Setup: setup,
		Sync:  Sync,
	})
}

// setup 资讯中心管理端接口。
//
// 数据源单独挂在 /news-sources，避免与 /news/:id 的路径参数混在一起。
// 开放接口走 API 密钥认证，这里只声明路径，认证中间件由框架统一挂载。
func setup(c *modulekit.Context) error {
	svc := NewService(c.DB, c.Cache, c.Log, c.Config.News.RetentionDays)
	svc.SetConfig(c.Config)
	// 会员模块是可选的：有就用，没有时高级内容控制退回"仅配置开关"的
	// 保守判定（非会员不可读高级内容）。装配顺序不定，等全部模块就绪后注入。
	c.After(func(c *modulekit.Context) error {
		if bc, ok := c.Lookup(modulekit.TokenMembership).(BenefitChecker); ok {
			svc.SetBenefitChecker(bc)
		}
		return nil
	})

	h := NewHandler(svc)
	c.Authed(func(g *routekit.Router) {
		g.GET("/news/stats", routekit.Perm("content:news:list"), h.Stats)
		g.GET("/news", routekit.Perm("content:news:list"), h.List)
		g.GET("/news/:id", routekit.Perm("content:news:view"), h.Detail)
		g.PUT("/news/:id", routekit.Perm("content:news:edit"), h.Update)
		g.PUT("/news/:id/status", routekit.Perm("content:news:edit"), h.SetStatus)
		g.DELETE("/news/:id", routekit.Perm("content:news:delete"), h.Delete)
		g.POST("/news/cleanup", routekit.Perm("content:news:cleanup"), h.Cleanup)

		g.GET("/news-sources", routekit.Perm("content:news:list"), h.Sources)
		g.POST("/news-sources", routekit.Perm("content:news:source"), h.CreateSource)
		g.PUT("/news-sources/:id", routekit.Perm("content:news:source"), h.UpdateSource)
		g.DELETE("/news-sources/:id", routekit.Perm("content:news:delete"), h.DeleteSource)

		g.GET("/news-categories", routekit.Perm("content:news:list"), h.Categories)
		g.POST("/news-categories", routekit.Perm("content:news:category"), h.CreateCategory)
		g.PUT("/news-categories/:id", routekit.Perm("content:news:category"), h.UpdateCategory)
		g.DELETE("/news-categories/:id", routekit.Perm("content:news:delete"), h.DeleteCategory)
	})

	// 开放接口的默认值：读默认公开（端侧不登录也能看），写必须密钥。
	// 两者都能在后台改——想收紧成"必须带密钥"就把读接口改成 api_key。
	open := NewOpenHandler(svc)
	c.Open(func(g *routekit.Router) {
		g.POST("/news/batch", routekit.APIKey("news:ingest"), open.Ingest)
		g.GET("/news/meta", routekit.Public("资讯分类与源等元信息，端侧启动即需要"), open.Meta)
		g.GET("/news", routekit.Public("资讯列表，端侧不登录也可浏览"), open.List)
		g.GET("/news/:id", routekit.Public("资讯详情，端侧不登录也可浏览"), open.Detail)
	})

	// 资讯是滚动窗口数据，清理任务与业务同生命周期，不依赖外部调度。
	c.Job("news.cleanup", func(ctx context.Context, p map[string]any) (string, error) {
		days := 0
		if v, ok := p["days"].(float64); ok {
			days = int(v)
		}
		n, err := svc.Cleanup(ctx, days)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("已清理 %d 条过期资讯", n), nil
	})
	return nil
}
