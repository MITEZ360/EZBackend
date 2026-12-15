package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/idgen"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// oauthFlow 通用 OAuth2 / OIDC 登录流程。
//
// 渠道完全由配置驱动：端点、scope、用户信息字段映射、绑定与注册策略
// 都在 config.OAuthProvider 里声明，新增渠道不需要改代码。
// Callback 完成授权码换取、用户信息拉取、账号绑定与本地会话签发。
func (f *oauthFlow) Callback(ctx context.Context, name, code, state, redirectURI string,
	meta ClientMeta) (*OAuthCallbackResult, error) {
	p, err := f.provider(name)
	if err != nil {
		return nil, err
	}
	key := oauthStatePrefix + state
	raw, err := f.svc.cache.Get(ctx, key)
	if err != nil || len(raw) == 0 {
		return nil, errs.BadRequest("登录状态已失效，请重新发起登录")
	}
	// state 一次性消费，防止重放
	_ = f.svc.cache.Delete(ctx, key)
	var st oauthState
	if err := json.Unmarshal(raw, &st); err != nil || st.Provider != strings.ToLower(name) {
		return nil, errs.BadRequest("登录状态不匹配")
	}
	if f.svc.cfg.OAuth.StateTTL > 0 &&
		time.Since(time.Unix(st.CreatedAt, 0)) > f.svc.cfg.OAuth.StateTTL {
		return nil, errs.BadRequest("登录已超时，请重新发起")
	}

	tok, err := f.exchange(ctx, p, code, redirectURI)
	if err != nil {
		return nil, err
	}
	prof, err := f.fetchProfile(ctx, p, tok)
	if err != nil {
		return nil, err
	}
	if prof.Subject == "" {
		return nil, errs.BadRequest("第三方用户信息缺少唯一标识，请检查 field_map.id")
	}

	user, err := f.resolveUser(ctx, p, st, prof)
	if err != nil {
		return nil, err
	}
	if user.Status != model.StatusEnabled {
		return nil, errs.Forbidden("账号已被禁用，请联系管理员")
	}

	if st.Mode == "bind" {
		if err := f.touchBinding(ctx, st.Provider, prof.Subject); err != nil {
			return nil, err
		}
		return &OAuthCallbackResult{Mode: "bind", Provider: name, Message: "已绑定第三方账号"}, nil
	}

	// 登录：复用账号密码登录的同一套会话签发逻辑
	if f.svc.cfg.Security.SessionSingle {
		_ = f.svc.RevokeUserSessions(ctx, user.ID)
	}
	pair, err := f.svc.issueSession(ctx, user, meta)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	f.svc.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
		"last_login_at": now, "last_login_ip": meta.IP,
		"login_count": gorm.Expr("login_count + 1"),
	})
	f.svc.writeLoginLog(ctx, user, meta, 1, "OAuth 登录成功（"+name+"）")
	_ = f.touchBinding(ctx, st.Provider, prof.Subject)
	info, err := f.svc.buildUserInfo(ctx, user)
	if err != nil {
		return nil, err
	}
	return &OAuthCallbackResult{Mode: "login", Provider: name, Token: pair, User: info}, nil
}

// resolveUser 按「已有绑定 → 关联已有账号 → 自动注册」顺序确定本地用户。
func (f *oauthFlow) resolveUser(ctx context.Context, p *oauthProvider, st oauthState,
	prof *oauthProfile) (*model.User, error) {
	provider := st.Provider
	var binding model.UserOAuthBinding
	err := f.svc.db.WithContext(ctx).
		Where("provider = ? AND subject = ?", provider, prof.Subject).First(&binding).Error
	if err == nil {
		// 绑定流程不允许把已被其它本地账号占用的外部账号静默「绑定成功」：
		// 否则这里会直接返回该绑定所属的用户，前端提示成功而关系并未建立。
		if st.Mode == "bind" && binding.UserID != st.UserID {
			return nil, errs.Conflict("该第三方账号已绑定其它本地账号，请先解绑")
		}
		var user model.User
		if e := f.svc.db.WithContext(ctx).First(&user, "id = ?", binding.UserID).Error; e == nil {
			return &user, nil
		}
		return nil, errs.Unauthorized("绑定账号不存在，请联系管理员")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	if st.Mode == "bind" {
		if st.UserID == "" {
			return nil, errs.Unauthorized("绑定会话已失效")
		}
		var user model.User
		if e := f.svc.db.WithContext(ctx).First(&user, "id = ?", st.UserID).Error; e != nil {
			return nil, errs.NotFound("待绑定账号不存在")
		}
		// 同一渠道只允许绑定一个外部账号，避免覆盖已有关系
		var n int64
		_ = f.svc.db.WithContext(ctx).Model(&model.UserOAuthBinding{}).
			Where("user_id = ? AND provider = ?", st.UserID, provider).Count(&n)
		if n > 0 {
			return nil, errs.Conflict("该渠道已绑定其它账号，请先解绑")
		}
		if e := f.createBinding(ctx, st.UserID, provider, prof); e != nil {
			return nil, e
		}
		return &user, nil
	}

	// 关联已有账号：只在邮箱已验证（或 provider 未提供该字段）时允许，
	// 否则攻击者可用任意邮箱抢占本地账号。
	if p.spec.LinkExisting && prof.Email != "" && prof.EmailVerified {
		matchBy := strings.ToLower(strings.TrimSpace(p.spec.MatchBy))
		if matchBy == "" {
			matchBy = "email"
		}
		column := "email"
		value := prof.Email
		if matchBy == "username" {
			column, value = "username", prof.Username
		}
		var user model.User
		if value != "" {
			e := f.svc.db.WithContext(ctx).Where(column+" = ?", value).First(&user).Error
			if e == nil {
				if e := f.createBinding(ctx, user.ID, provider, prof); e != nil {
					return nil, e
				}
				return &user, nil
			}
			if !errors.Is(e, gorm.ErrRecordNotFound) {
				return nil, e
			}
		}
	}

	if !p.spec.AutoRegister {
		return nil, errs.Forbidden("该第三方账号尚未绑定本地账号，请联系管理员或改用账号密码登录")
	}
	return f.registerUser(ctx, p, provider, prof)
}

func (f *oauthFlow) createBinding(ctx context.Context, userID, provider string, prof *oauthProfile) error {
	b := &model.UserOAuthBinding{
		UserID: userID, Provider: provider, Subject: prof.Subject,
		Email: prof.Email, Username: prof.Username, Nickname: prof.Nickname,
		Avatar: prof.Avatar, RawProfile: string(prof.Raw),
	}
	if len(b.RawProfile) > 8192 {
		b.RawProfile = b.RawProfile[:8192]
	}
	now := time.Now()
	b.LastLoginAt = &now
	if err := f.svc.db.WithContext(ctx).Create(b).Error; err != nil {
		// 并发下由唯一索引兜底，把各驱动差异化的约束错误转成可读提示
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate") {
			return errs.Conflict("该第三方账号已被绑定，请刷新后重试")
		}
		return err
	}
	return nil
}

func (f *oauthFlow) touchBinding(ctx context.Context, provider, subject string) error {
	return f.svc.db.WithContext(ctx).Model(&model.UserOAuthBinding{}).
		Where("provider = ? AND subject = ?", provider, subject).
		Update("last_login_at", time.Now()).Error
}

// registerUser 自动注册本地账号。密码为随机串（外部账号无法直接密码登录，
// 需要时由管理员重置），并分配配置里的默认角色。
func (f *oauthFlow) registerUser(ctx context.Context, p *oauthProvider, provider string,
	prof *oauthProfile) (*model.User, error) {
	username := strings.TrimSpace(prof.Username)
	if username == "" {
		username = provider + "_" + shorten(prof.Subject, 12)
	}
	username = sanitizeUsername(username)
	base := username
	for i := 2; ; i++ {
		var n int64
		if err := f.svc.db.WithContext(ctx).Model(&model.User{}).Where("username = ?", username).Count(&n).Error; err != nil {
			return nil, err
		}
		if n == 0 {
			break
		}
		username = fmt.Sprintf("%s_%d", base, i)
	}
	nickname := strings.TrimSpace(prof.Nickname)
	if nickname == "" {
		nickname = username
	}
	hash, err := authn.HashPassword(idgen.Token(32))
	if err != nil {
		return nil, err
	}
	user := &model.User{
		Username: username, Password: hash, Nickname: nickname,
		Email: prof.Email, Avatar: prof.Avatar, Status: model.StatusEnabled,
		Remark: "由 " + provider + " 自动注册",
	}
	if len(user.Avatar) > 255 {
		user.Avatar = ""
	}

	err = f.svc.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(user).Error; err != nil {
			return err
		}
		if len(p.spec.DefaultRoles) > 0 {
			var roleIDs []string
			if err := tx.Model(&model.Role{}).
				Where("code IN ? AND status = ?", p.spec.DefaultRoles, model.StatusEnabled).
				Pluck("id", &roleIDs).Error; err != nil {
				return err
			}
			for _, rid := range roleIDs {
				if err := tx.Create(&model.UserRole{UserID: user.ID, RoleID: rid}).Error; err != nil {
					return err
				}
			}
		}
		b := &model.UserOAuthBinding{
			UserID: user.ID, Provider: provider, Subject: prof.Subject,
			Email: prof.Email, Username: prof.Username, Nickname: prof.Nickname,
			Avatar: prof.Avatar, RawProfile: string(prof.Raw),
		}
		if len(b.RawProfile) > 8192 {
			b.RawProfile = b.RawProfile[:8192]
		}
		return tx.Create(b).Error
	})
	if err != nil {
		return nil, err
	}
	f.svc.log.Info("OAuth 自动注册用户", zap.String("provider", provider),
		zap.String("username", username))
	return user, nil
}
