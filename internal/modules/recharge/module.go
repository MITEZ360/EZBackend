package recharge

import (
	"context"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

func init() {
	modulekit.Register(modulekit.Spec{
		Pkg:       "github.com/MITEZ360/tenon/internal/modules/recharge",
		Name:      "recharge",
		Label:     "会员充值",
		Desc:      "会员等级售价、充值下单、微信/支付宝支付回调与订单管理",
		DependsOn: []string{"membership"},
		Models:    []any{&model.RechargeOrder{}, &model.PaymentConfig{}},
		Menus: []modulekit.Menu{
			modulekit.DirSystem,
			{ID: "m_recharge", Parent: "m_system", Name: "充值订单", Type: model.MenuPage, Path: "/recharge",
				Icon: "wallet", Perm: "system:recharge:list", Sort: 11},
			{ID: "m_recharge_pay_config", Parent: "m_recharge", Name: "支付配置", Type: model.MenuButton,
				Perm: "system:recharge:config"},
		},
		ConfigGroups: []modulekit.ConfigGroup{
			// 渠道凭据在「充值订单 → 支付配置」里维护（独立加密存储、保存即生效），
			// 这里只放总开关，避免两处配置打架。
			{Name: "payment", Label: "支付", Desc: "在线支付总开关；渠道参数在充值订单页维护", Order: 120},
		},
		Configs: []modulekit.ConfigItem{
			{Key: "payment.enabled", Group: "payment", Name: "启用在线支付", Type: "bool",
				Desc: "总开关；渠道参数在充值订单页的支付配置里维护", Default: "false", Restart: true},
		},
		Setup: setup,
		Sync:  syncDefaultPrices,
	})
}

// setup 会员充值的公开回调与登录后接口。
//
// 支付回调必须公开（网关直接 POST），验签在 handler 内部完成；
// 查询与下单只需登录，订单管理与支付配置走独立权限点。
func setup(c *modulekit.Context) error {
	memSvc, err := modulekit.Need[modulekit.Grantor](c, modulekit.TokenMemberGrant)
	if err != nil {
		return err
	}
	svc := NewService(c.DB, c.Config, c.Cache, memSvc, c.Log)
	h := NewHandler(svc, c.Config.Server.TrustProxy)

	c.Public(func(g *routekit.Router) {
		g.POST("/pay/notify/wechat", routekit.Anon("微信支付异步回调，以签名校验代替身份"), h.WechatNotify)
		g.POST("/pay/notify/alipay", routekit.Anon("支付宝异步回调，以签名校验代替身份"), h.AlipayNotify)
	})

	c.Authed(func(g *routekit.Router) {
		g.GET("/recharge/channels", routekit.Self(), h.Available)
		g.POST("/recharge/orders", routekit.Self(), h.Create)
		g.GET("/recharge/orders", routekit.Self(), h.List)
		g.GET("/recharge/orders/:orderNo", routekit.Self(), h.Query)
		g.POST("/recharge/orders/:orderNo/close", routekit.Self(), h.Close)

		g.GET("/recharge/admin/orders", routekit.Perm("system:recharge:list"), h.AdminList)
		g.GET("/recharge/admin/payment-config", routekit.Perm("system:recharge:config"), h.PaymentConfig)
		g.PUT("/recharge/admin/payment-config", routekit.Perm("system:recharge:config"), h.SavePaymentConfig)
	})
	return nil
}

// syncDefaultPrices 给内置会员等级补一个示例售价。
//
// 只在价格为 0 时写入，管理员改过的价格不会被覆盖；默认发行版没有
// recharge 模块，Sync 不执行，等级价格保持 0，会员页面不会出现买不了的价签。
func syncDefaultPrices(ctx context.Context, db *gorm.DB) error {
	prices := map[string]int64{"silver": 9900, "gold": 29900, "platinum": 99900}
	for code, price := range prices {
		if err := db.WithContext(ctx).Model(&model.MembershipLevel{}).
			Where("code = ? AND price = 0", code).Update("price", price).Error; err != nil {
			return err
		}
	}
	return nil
}
