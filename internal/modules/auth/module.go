package auth

import (
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:   "github.com/MITEZ360/tenon/internal/modules/auth",
		Name:  "auth",
		Label: "登录认证",
		Desc:  "登录、令牌刷新与在线会话，公开接口依赖，不可关闭",
		// 登录成功后要渲染身份对应的菜单与权限点，因此依赖菜单模块；
		// 个人资料自助修改开关存放在系统参数（config 模块），需要读取其值。
		DependsOn: []string{"menu", "config"},
		AlwaysOn:  true,
		// 第三方账号绑定关系跟着认证模块走。
		Models: []any{&model.UserOAuthBinding{}},
		Setup:  setup,
	})
}

func setup(c *modulekit.Context) error {
	menuSvc, err := modulekit.Need[modulekit.MenuProvider](c, modulekit.TokenMenu)
	if err != nil {
		return err
	}
	cfgReader, err := modulekit.Need[modulekit.SysConfigReader](c, modulekit.TokenSysConfig)
	if err != nil {
		return err
	}
	svc := NewService(c.DB, c.Cache, c.JWT, c.Captcha, c.Config, c.Log, c.Authz, menuSvc, c.Storage)
	svc.SetSysConfig(cfgReader)
	h := NewHandler(svc, c.Config.Server.TrustProxy)
	// 鉴权中间件用它校验会话是否已被踢下线。
	c.Sessions = h
	// 自助注册/短信登录（cnauth）要在凭据校验后签发同一套会话与登录日志，
	// 供给服务实例而不是复制一份令牌逻辑。
	c.Provide(modulekit.TokenAuth, svc)
	// 用户模块重置口令/重置两步验证时要作废目标用户全部会话。会话缓存由本
	// 模块持有，只能由本模块清理，因此提供一个只暴露「作废」的最小契约。
	c.Provide(modulekit.TokenSessionAdmin, svc)

	c.Public(func(g *routekit.Router) {
		g.GET("/auth/captcha", routekit.Anon("登录前需要图形验证码"), h.Captcha)
		// 失败后由前端主动调用：返回是否需要验证码，以及一次性的 PoW 挑战
		g.GET("/auth/verification", routekit.Anon("登录失败后查询需要的人机校验"), h.Verification)
		g.POST("/auth/login", routekit.Anon("登录入口"), h.Login)
		g.POST("/auth/signup", routekit.Anon("通用账号自助注册入口"), h.Signup)
		g.POST("/auth/refresh", routekit.Anon("访问令牌过期后用刷新令牌换取新令牌"), h.Refresh)
		g.GET("/public/config", routekit.Anon("登录页需要站点名称、Logo 等品牌配置"), h.PublicConfig)

		// 配置化第三方登录：渠道列表、发起授权与回调均无需登录。
		g.GET("/oauth/providers", routekit.Anon("登录页展示可用的第三方登录渠道"), h.OAuthProviders)
		g.GET("/oauth/authorize/:name", routekit.Anon("第三方登录跳转入口，由浏览器直接打开"), h.OAuthAuthorize)
		g.GET("/oauth/callback/:name", routekit.Anon("第三方渠道回调，请求来自外部站点"), h.OAuthCallback)
	})

	c.Authed(func(g *routekit.Router) {
		g.POST("/auth/logout", routekit.SelfLocked(), h.Logout)
		g.GET("/auth/profile", routekit.SelfLocked(), h.Profile)
		g.PUT("/auth/profile", routekit.SelfLocked(), h.UpdateProfile)
		g.POST("/auth/profile/avatar", routekit.SelfLocked(), h.UploadAvatar)
		g.PUT("/auth/preferences", routekit.SelfLocked(), h.UpdatePreferences)
		g.PUT("/auth/password", routekit.SelfLocked(), h.ChangePassword)
		g.POST("/auth/totp/setup", routekit.SelfLocked(), h.SetupTOTP)
		g.POST("/auth/totp/enable", routekit.SelfLocked(), h.EnableTOTP)
		g.POST("/auth/totp/disable", routekit.SelfLocked(), h.DisableTOTP)
		g.POST("/auth/totp/recovery", routekit.SelfLocked(), h.RegenerateRecoveryCodes)
		g.GET("/auth/sessions", routekit.SelfLocked(), h.Sessions)
		g.DELETE("/auth/sessions/:id", routekit.SelfLocked(), h.RevokeSession)

		// 第三方账号绑定（需登录）。静态段与 :name 分在不同层级，避免 Gin 通配冲突。
		g.GET("/oauth/bindings", routekit.SelfLocked(), h.OAuthBindings)
		g.POST("/oauth/bind/:name", routekit.SelfLocked(), h.OAuthBind)
		g.DELETE("/oauth/bindings/:name", routekit.SelfLocked(), h.OAuthUnbind)
	})
	return nil
}
