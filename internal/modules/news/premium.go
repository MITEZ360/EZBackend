package news

import (
	"context"
	"time"

	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/config"
)

// BenefitKeyPremium 是解锁高级内容所需的会员权益标识。
// 会员等级里配置同名权益（值为 true 等非假值）即可解锁。
const BenefitKeyPremium = "news.premium"

// BenefitChecker 是会员权益判定的最小契约。
// 由 membership 模块提供；模块之间不互相导入，经 TokenMembership 可选注入。
type BenefitChecker interface {
	HasBenefit(ctx context.Context, userID, key string) (bool, error)
}

// SetConfig 注入运行配置指针。config.Apply 会原地覆盖该结构体，
// 因此高级内容开关与历史窗口可以热生效，无需重启。
func (s *Service) SetConfig(cfg *config.Config) { s.cfg = cfg }

// SetBenefitChecker 注入会员权益判定器（可选，未启用会员模块时保持 nil）。
func (s *Service) SetBenefitChecker(bc BenefitChecker) { s.benefits = bc }

// PremiumEnabled 返回是否启用高级内容会员控制。
func (s *Service) PremiumEnabled() bool {
	return s != nil && s.cfg != nil && s.cfg.News.Premium
}

// FreeWindowDays 返回非会员可见的历史天数上限；0 表示不限制。
func (s *Service) FreeWindowDays() int {
	if s == nil || s.cfg == nil || s.cfg.News.FreeWindowDays <= 0 {
		return 0
	}
	return s.cfg.News.FreeWindowDays
}

// CanReadPremium 判断调用方能否读取高级内容（或突破非会员历史窗口）。
//
// 未开启 news.premium 时一律放行；开启后：
//   - 机器身份（API 密钥）放行——密钥由管理员签发，代表受信集成方；
//   - 匿名或非会员拒绝；
//   - 登录用户需持有 news.premium 会员权益；未装配 membership 模块时无人拥有。
func (s *Service) CanReadPremium(ctx context.Context, id *authn.Identity) (bool, error) {
	if !s.PremiumEnabled() {
		return true, nil
	}
	if id == nil {
		return false, nil
	}
	if id.IsService() {
		return true, nil
	}
	if s.benefits == nil || id.UserID == "" {
		return false, nil
	}
	return s.benefits.HasBenefit(ctx, id.UserID, BenefitKeyPremium)
}

// PremiumCutoff 返回非会员可见的最早发布时间；无需收紧时返回零值。
func (s *Service) PremiumCutoff(canRead bool) time.Time {
	if !s.PremiumEnabled() || canRead {
		return time.Time{}
	}
	days := s.FreeWindowDays()
	if days <= 0 {
		return time.Time{}
	}
	window := time.Duration(days) * 24 * time.Hour
	if window >= s.retention {
		return time.Time{}
	}
	return time.Now().UTC().Add(-window)
}
