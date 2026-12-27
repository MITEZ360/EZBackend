package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
	"github.com/MITEZ360/tenon/pkg/telemetry"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Login 校验凭据并签发令牌。
func (s *Service) Login(ctx context.Context, in *LoginInput, meta ClientMeta) (*TokenPair, *UserInfo, error) {
	fails := s.challengeScore(ctx, in.Username, meta.IP)
	if locked, ttl := s.failureState(ctx, in.Username, meta.IP); locked {
		// 逐个尝试都计一次：这条曲线的形状就是「有人在持续打这个账号」的证据。
		// 指标不带 username（随机用户名会把标签基数打爆），具体是哪个账号看这里。
		telemetry.ObserveAuthLockout("account_source")
		s.log.Warn("登录被锁定",
			zap.String("username", in.Username),
			zap.String("client_ip", meta.IP),
			zap.Duration("remaining", ttl),
			zap.String("scope", "account_source"))
		return nil, nil, errs.New(http.StatusLocked, errs.CodeAccountLocked,
			i18n.Tf(ctx, "账号已锁定，请 {0} 分钟后再试", int(ttl.Minutes())+1))
	}

	// PoW 在验证码之前：先卡计算成本，再卡人机区分。
	// 顺序不影响强度（两层都要过），但先算 PoW 能省掉验证码的存储分配，
	// 也让攻击者在付出成本前拿不到任何反馈。
	if s.currentConfig().Security.POWEnabled && fails >= s.captchaThreshold()*2 {
		if in.POWChallenge == "" ||
			!s.pow.Verify(ctx, in.POWChallenge, in.POWNonce, s.powDifficulty(fails)) {
			// 与验证码错误一样计数：不计数的话，攻击者只要「一直不带 PoW」
			// 就能把风险分停在阈值上，永远到不了锁定。
			s.onLoginFail(ctx, "", in.Username, meta.IP, meta, "缺少人机校验")
			return nil, nil, errs.BadRequest("需要完成人机校验")
		}
	}
	// 人机校验按失败次数阶梯触发，而不是全局开关：
	// 正常用户一次成功，永远看不到验证码；被爆破的账号/出口才会被要求。
	needCaptcha := s.currentConfig().Security.CaptchaEnabled || fails >= s.captchaThreshold()
	if needCaptcha && !s.captcha.Peek(in.CaptchaID, in.CaptchaCode) {
		// 验证码错误也要计数：否则攻击者只要不带验证码就能把风险分卡在阈值上，
		// 永远触发不到 PoW 那一级。
		s.onLoginFail(ctx, "", in.Username, meta.IP, meta, "验证码错误")
		return nil, nil, errs.BadRequest("验证码错误或已过期")
	}
	keepCaptcha := false
	if needCaptcha {
		// 先只校验不消费：开启两步验证时，密码通过后还要用同一个验证码提交动态码。
		defer func() {
			if !keepCaptcha {
				s.captcha.Drop(in.CaptchaID)
			}
		}()
	}

	var user model.User
	err := s.db.WithContext(ctx).Where("username = ?", in.Username).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			s.onLoginFail(ctx, "", in.Username, meta.IP, meta, "用户名或密码错误")
			return nil, nil, errs.Unauthorized("用户名或密码错误")
		}
		return nil, nil, err
	}
	if !authn.CheckPassword(user.Password, in.Password) {
		s.onLoginFail(ctx, user.ID, in.Username, meta.IP, meta, "用户名或密码错误")
		return nil, nil, errs.Unauthorized("用户名或密码错误")
	}
	if user.Status != model.StatusEnabled {
		s.onLoginFail(ctx, user.ID, in.Username, meta.IP, meta, "账号已被禁用")
		return nil, nil, errs.Forbidden("账号已被禁用，请联系管理员")
	}
	if user.TOTPEnabled {
		if err := s.verifySecondFactor(ctx, &user, in); err != nil {
			var e *errs.Error
			if errors.As(err, &e) && e.Code == CodeTOTPRequired {
				keepCaptcha = true // 留给第二次提交
			} else if errors.As(err, &e) {
				s.onLoginFail(ctx, user.ID, in.Username, meta.IP, meta, e.Message)
			}
			return nil, nil, err
		}
	}

	s.clearFail(ctx, in.Username, meta.IP)
	if s.currentConfig().Security.SessionSingle {
		_ = s.RevokeUserSessions(ctx, user.ID)
	}
	pair, err := s.completeLogin(ctx, &user, meta)
	if err != nil {
		return nil, nil, err
	}

	info, err := s.buildUserInfo(ctx, &user)
	if err != nil {
		return nil, nil, err
	}
	return pair, info, nil
}

// SignIn 为已经完成凭据校验的用户签发会话并更新登录统计。
// 自助注册与短信登录（cnauth 模块）在校验完成后调用本方法，避免复制登录态逻辑。
func (s *Service) SignIn(ctx context.Context, user *model.User, meta ClientMeta) (*TokenPair, *UserInfo, error) {
	if user.Status != model.StatusEnabled {
		return nil, nil, errs.Forbidden("账号已被禁用，请联系管理员")
	}
	s.clearFail(ctx, user.Username, meta.IP)
	if s.currentConfig().Security.SessionSingle {
		_ = s.RevokeUserSessions(ctx, user.ID)
	}
	pair, err := s.completeLogin(ctx, user, meta)
	if err != nil {
		return nil, nil, err
	}
	info, err := s.buildUserInfo(ctx, user)
	if err != nil {
		return nil, nil, err
	}
	return pair, info, nil
}

// completeLogin 把会话创建与用户登录统计合并进同一事务（3 次写降为 2 次），
// 事务提交后再写会话缓存与登录日志。登录日志沿用"写失败只告警"的语义，
// 不因为审计表异常而阻塞用户登录。
func (s *Service) completeLogin(ctx context.Context, user *model.User, meta ClientMeta) (*TokenPair, error) {
	var pair *TokenPair
	var sid string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		pair, sid, err = s.buildSession(ctx, tx, user, meta)
		if err != nil {
			return err
		}
		now := time.Now()
		return tx.Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
			"last_login_at": now,
			"last_login_ip": meta.IP,
			"login_count":   gorm.Expr("login_count + 1"),
		}).Error
	})
	if err != nil {
		return nil, err
	}
	_ = s.cache.Set(ctx, "sess:"+sid, []byte(user.ID), s.jwt.RefreshTTL())
	s.writeLoginLog(ctx, user, meta, 1, "登录成功")
	return pair, nil
}

// ---- 登录风控 ----

// powDifficulty 按失败次数给出难度：基础难度 + 每多失败 3 次加 2 位，上限 24。
//
// 递增而不是固定：正常用户第一次触发时算得很快，持续爆破的人成本指数上升。
// 上限 24 位（约 1600 万次哈希）是为了不让低端设备算到秒级以上——再高
// 正常人会开始感觉到卡。
func (s *Service) powDifficulty(fails int) int {
	base := s.currentConfig().Security.POWDifficulty
	if base <= 0 {
		base = 16
	}
	extra := (fails - s.captchaThreshold()*2) / 3 * 2
	if extra < 0 {
		extra = 0
	}
	d := base + extra
	if d > 24 {
		d = 24
	}
	return d
}

// Verification 返回该来源当前需要的人机校验，并下发 PoW 挑战。
//
// 登录失败后由前端主动调用：把它做成独立接口而不是塞进错误响应，是因为
// 挑战必须一次一换，放进错误体里会被缓存或重放。
func (s *Service) Verification(ctx context.Context, username string, meta ClientMeta) Verification {
	fails := s.challengeScore(ctx, username, meta.IP)
	v := Verification{}
	if s.currentConfig().Security.CaptchaEnabled || fails >= s.captchaThreshold() {
		v.CaptchaRequired = true
	}
	if s.currentConfig().Security.POWEnabled && fails >= s.captchaThreshold()*2 {
		v.POWRequired = true
		v.POWDifficulty = s.powDifficulty(fails)
		if ch, err := s.pow.Challenge(ctx, v.POWDifficulty); err == nil {
			v.POWChallenge = ch
		}
	}
	return v
}

// 失败计数分三种键，各自回答一个不同的问题：
//
//	login:fail:u:<username>              账号全域失败数 —— 决定挑战难度
//	login:fail:ip:<ip>                   来源全域失败数 —— 决定是否要验证码（防扫号）
//	login:fail:u:<username>:ip:<ip>      账号 + 来源的组合 —— 硬锁的唯一依据
//
// 硬锁只看组合键，是这套设计的关键。锁在账号上时，任何人从任何 IP 输错别人的
// 用户名 N 次就能把该账号锁死，而且每补一次失败就重置 TTL，等于可以永久锁住
// 一个账号——这是比爆破更便宜的 DoS。锁在 (账号, 来源) 上之后，攻击者只能锁住
// 「他自己这个 IP 登这个账号」，受害者从自己的 IP 登录不受任何影响。
//
// 组合锁带来一个反问：换 IP 不就绕过了？是，但每换一次 IP 只换来 N 次尝试机会，
// 而且账号全域计数跨 IP 累加，PoW 难度按它升级（上限 24 位，约 1600 万次哈希）。
// 再叠上认证入口按 IP 的额度（auth_rps/auth_burst，IPv6 聚合到 /64），
// 分布式爆破的边际成本随 IP 数量线性下降、随难度指数上升，实际不成立。
func accountFailKey(username string) string {
	return "login:fail:u:" + strings.ToLower(username)
}

func sourceFailKey(ip string) string {
	return "login:fail:ip:" + ipOrUnknown(ip)
}

func pairFailKey(username, ip string) string {
	return accountFailKey(username) + ":ip:" + ipOrUnknown(ip)
}

// ipOrUnknown 让空来源退化为同一个占位值而不是退化到账号级。
// 退化到账号级等于又把硬锁变回「锁账号」，DoS 面原样回来。
func ipOrUnknown(ip string) string {
	if ip == "" {
		return "unknown"
	}
	return ip
}

// failCountKeys 是每次失败都要累加的三个键。
func (s *Service) failCountKeys(username, ip string) []string {
	return []string{accountFailKey(username), sourceFailKey(ip), pairFailKey(username, ip)}
}

// resetKeys 是登录成功后要清零的键：账号全域与组合键。
//
// 不清 sourceFailKey：否则攻击者用自己的合法账号成功登录一次，就能把整个出口
// （NAT 后面几百人）的扫号计数一起抹掉。
func (s *Service) resetKeys(username, ip string) []string {
	return []string{accountFailKey(username), pairFailKey(username, ip)}
}

// auditScore 决定人机校验的门槛，只看「这个来源对这个账号」与「这个来源」。
//
// 刻意不把账号全域计数放进来：那会让攻击者成为门槛的操纵者——他只要持续输错
// 别人的用户名，受害者从自己干净的 IP 登录也要算一次最高难度的 PoW。
// 攻击者能影响受害者的登录体验，就是一条免费的 DoS 路径。
//
// 来源计数折半是因为 NAT：一个出口后面几百人，同一个阈值会让整栋楼一起
// 被要求验证码。
func (s *Service) auditScore(ctx context.Context, username, ip string) int {
	pair := s.countKey(ctx, pairFailKey(username, ip))
	source := s.countKey(ctx, sourceFailKey(ip)) / 2
	if source > pair {
		return source
	}
	return pair
}

// accountAttackThreshold 是「该账号正在被分布式爆破」的判定线。
//
// 取锁定阈值的 6 倍而不是单独配置：运维调锁定阈值时，这条线自动跟着走，
// 不需要同时维护两个数。默认 8 × 6 = 48 次失败。
func (s *Service) accountAttackThreshold() int {
	return s.lockThreshold() * 6
}

// accountUnderAttack 报告该账号是否已被分布式爆破：账号全域失败到阈值。
//
// 这是唯一保留「账号全域计数」的地方，作用不是锁定而是**提升所有来源的门槛**。
// 为什么需要它：分布式爆破每个 IP 只试一两次，组合键与来源键都到不了阈值，
// 单看来源永远拦不住。此时要求全来源过一次 PoW 是合理的——受害者仍能登录，
// 只是多算一次哈希；攻击者每换一个 IP 也逃不掉。
func (s *Service) accountUnderAttack(ctx context.Context, username string) bool {
	return s.countKey(ctx, accountFailKey(username)) >= s.accountAttackThreshold()
}

// challengeScore 是最终用于阶梯判定的分数。
//
// 常态用 auditScore；账号被分布式爆破时并入账号全域计数，让难度跟着攻击总量
// 上升。两条路都只影响「要不要算 PoW」，不影响「能不能登录」——锁定仍然只看
// (账号, 来源) 组合键。
func (s *Service) challengeScore(ctx context.Context, username, ip string) int {
	score := s.auditScore(ctx, username, ip)
	if s.accountUnderAttack(ctx, username) {
		if n := s.countKey(ctx, accountFailKey(username)); n > score {
			return n
		}
	}
	return score
}

func (s *Service) countKey(ctx context.Context, key string) int {
	b, err := s.cache.Get(ctx, key)
	if err != nil || len(b) == 0 {
		return 0
	}
	var n int
	_, _ = fmt.Sscanf(string(b), "%d", &n)
	return n
}

// lockThreshold 返回锁定阈值；旧配置只有 max_login_fail，保持兼容。
func (s *Service) lockThreshold() int {
	if v := s.currentConfig().Security.FailLockAfter; v > 0 {
		return v
	}
	if v := s.currentConfig().Security.MaxLoginFail; v > 0 {
		return v
	}
	return 8
}

// captchaThreshold 返回「要求人机校验」的失败次数。
func (s *Service) captchaThreshold() int {
	if v := s.currentConfig().Security.FailCaptchaAfter; v > 0 {
		return v
	}
	return 3
}

// failureState 返回该 (账号, 来源) 是否锁定与剩余锁定时长。
//
// 只读组合键。账号全域计数不参与锁定——那样等于「任何来源都能锁死这个账号」，
// 攻击者不需要知道密码就能让真实用户登不进来。
func (s *Service) failureState(ctx context.Context, username, ip string) (bool, time.Duration) {
	key := pairFailKey(username, ip)
	if s.countKey(ctx, key) < s.lockThreshold() {
		return false, 0
	}
	ttl, err := s.cache.TTL(ctx, key)
	if err != nil || ttl <= 0 {
		ttl = s.currentConfig().Security.LockDuration
	}
	return true, ttl
}

func (s *Service) onLoginFail(ctx context.Context, userID, username, ip string, meta ClientMeta, msg string) {
	for _, key := range s.failCountKeys(username, ip) {
		n, _ := s.cache.Incr(ctx, key, 1)
		if n == 1 {
			_ = s.cache.Expire(ctx, key, s.currentConfig().Security.LockDuration)
		}
	}
	s.writeLoginLog(ctx, &model.User{Base: model.Base{ID: userID}, Username: username}, meta, 0, msg)
}

func (s *Service) clearFail(ctx context.Context, username, ip string) {
	_ = s.cache.Delete(ctx, s.resetKeys(username, ip)...)
}
