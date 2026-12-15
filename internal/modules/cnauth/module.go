package cnauth

import (
	"fmt"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/internal/platform/sms"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:       "github.com/MITEZ360/tenon/internal/modules/cnauth",
		Name:      "cnauth",
		Label:     "自助注册与短信登录",
		Desc:      "手机号注册、短信验证码登录、找回密码；会话签发复用认证模块，不另立一套登录态",
		DependsOn: []string{"auth"},
		Models:    []any{&model.SMSCode{}},
		ConfigGroups: []modulekit.ConfigGroup{
			{Name: "cn", Label: "注册与短信", Desc: "自助注册、短信登录与短信网关", Order: 110},
		},
		Configs: []modulekit.ConfigItem{
			{Key: "cn.register_enabled", Group: "cn", Name: "开放自助注册", Type: "bool",
				Desc: "关闭后注册接口不再接受新账号，已有账号不受影响", Default: "false", Restart: true},
			{Key: "cn.sms_login_enabled", Group: "cn", Name: "开放短信验证码登录", Type: "bool",
				Desc: "需先配置短信网关；关闭后短信登录与手机号找回密码不可用", Default: "false", Restart: true},
			{Key: "cn.code_ttl", Group: "cn", Name: "验证码有效期", Type: "duration",
				Desc: "验证码从下发到失效的时长", Default: "5m", Restart: true},
			{Key: "cn.code_length", Group: "cn", Name: "验证码位数", Type: "int",
				Desc: "4-8 位，修改后仅影响新下发的验证码", Default: "6", Restart: true, Min: modulekit.Num(4), Max: modulekit.Num(8)},
			{Key: "cn.daily_send_limit", Group: "cn", Name: "单手机号每日发送上限", Type: "int",
				Desc: "按自然日统计，防止短信轰炸", Default: "10", Restart: true, Min: modulekit.Num(1)},
			{Key: "sms.provider", Group: "cn", Name: "短信网关", Type: "string",
				Desc: "mock 只把验证码写进日志，用于本地联调", Default: "mock",
				Options: []string{"mock", "aliyun", "tencent"}, Restart: true},
			{Key: "sms.access_key_id", Group: "cn", Name: "短信 AccessKey ID", Type: "string",
				Desc: "阿里云 / 腾讯云访问密钥 ID", Default: "", Restart: true},
			{Key: "sms.access_key_secret", Group: "cn", Name: "短信 AccessKey Secret", Type: "secret",
				Desc: "加密存储；提交 ****** 表示不修改", Default: "", Restart: true, Secret: true},
			{Key: "sms.sign_name", Group: "cn", Name: "短信签名", Type: "string",
				Desc: "已在运营商备案的签名", Default: "", Restart: true},
			{Key: "sms.template_code", Group: "cn", Name: "验证码模板编号", Type: "string",
				Desc: "模板正文需含验证码变量", Default: "", Restart: true},
			{Key: "sms.region", Group: "cn", Name: "短信地域", Type: "string",
				Desc: "阿里云地域，腾讯云可留空", Default: "cn-hangzhou", Restart: true},
		},
		Setup: setup,
	})
}

// setup 挂公开入口：注册、验证码、短信登录、重置密码。
// 都挂在 /api/v1 的公开分组下，走 IP 限流，不需要登录。
func setup(c *modulekit.Context) error {
	authSvc, err := modulekit.Need[modulekit.Signer](c, modulekit.TokenAuth)
	if err != nil {
		return err
	}
	// 未配置短信网关时 sender 为 nil，服务照常构造：注册与短信登录会在
	// 下发验证码这一步给出明确错误，而不是启动就失败。
	sender, err := sms.New(c.Config.SMS, c.Log)
	if err != nil {
		return fmt.Errorf("初始化短信网关失败: %w", err)
	}

	svc := NewService(c.DB, c.Config, authSvc, c.Authz, sender, c.Log)
	h := NewHandler(svc, c.Config.Server.TrustProxy)

	c.Public(func(g *routekit.Router) {
		g.GET("/public/cn-config", routekit.Anon("注册登录页读取协议与备案信息"), h.PublicConfig)
		g.POST("/auth/register", routekit.Anon("注册入口"), h.Register)
		g.POST("/auth/sms/code", routekit.Anon("注册与手机号登录发送短信验证码"), h.SendCode)
		g.POST("/auth/login/phone", routekit.Anon("手机验证码登录入口"), h.LoginByPhone)
		g.POST("/auth/password/reset", routekit.Anon("忘记密码自助重置"), h.ResetPassword)
	})
	return nil
}
