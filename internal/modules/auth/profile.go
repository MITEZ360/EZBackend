package auth

import (
	"context"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/uipref"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
	"time"
)

// Profile 返回个人资料、菜单与权限。
func (s *Service) Profile(ctx context.Context, identity *authn.Identity) (*Profile, error) {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", identity.UserID).Error; err != nil {
		return nil, errs.NotFound("用户不存在")
	}
	info, err := s.buildUserInfo(ctx, &user)
	if err != nil {
		return nil, err
	}
	menus, perms, err := s.menuSvc.ForUser(ctx, user.ID, user.IsSuper)
	if err != nil {
		return nil, err
	}
	info.Perms = perms
	if user.IsSuper {
		info.Perms = []string{"*"}
	}
	info.SessionID = identity.SessionID
	if user.TOTPEnabled {
		info.RecoveryCodesLeft = s.countRecoveryCodes(ctx, user.ID)
	}
	return &Profile{User: info, Menus: menus}, nil
}

// UpdateProfile 更新个人资料。
func (s *Service) UpdateProfile(ctx context.Context, userID string, in *UpdateProfileInput) error {
	return s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{
		"nickname": in.Nickname, "real_name": in.RealName, "email": in.Email,
		"phone": in.Phone, "avatar": in.Avatar, "gender": in.Gender,
	}).Error
}

// UpdatePreferences 保存语言、时区与外观偏好；空字符串表示清空并回退系统默认。
func (s *Service) UpdatePreferences(ctx context.Context, userID string, in *UpdatePreferencesInput) error {
	updates := map[string]any{}
	if in.Locale != "" {
		updates["locale"] = in.Locale
	}
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			return errs.BadRequest("时区无效")
		}
		updates["timezone"] = in.Timezone
	}
	if in.Theme != nil {
		if *in.Theme == "" {
			// 空串 = 清除个人偏好，跟随系统默认
			updates["theme"] = ""
		} else {
			theme, err := uipref.NormalizeTheme(*in.Theme)
			if err != nil {
				return errs.BadRequest("主题偏好格式无效")
			}
			updates["theme"] = theme
		}
	}
	if len(updates) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Updates(updates).Error
}

// ChangePassword 修改密码并吊销其它会话。
func (s *Service) ChangePassword(ctx context.Context, userID, sessionID string, in *ChangePasswordInput) error {
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", userID).Error; err != nil {
		return errs.NotFound("用户不存在")
	}
	if !authn.CheckPassword(user.Password, in.OldPassword) {
		return errs.BadRequest("原密码不正确")
	}
	if in.OldPassword == in.NewPassword {
		return errs.BadRequest("新密码不能与原密码相同")
	}
	if err := s.checkPasswordPolicy(ctx, in.NewPassword); err != nil {
		return err
	}
	hash, err := authn.HashPassword(in.NewPassword)
	if err != nil {
		return err
	}
	// 改密同时清掉「必须先改密」标记：这是用户自己设定的口令，闸门可以打开了。
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).
		Updates(map[string]any{"password": hash, "password_reset": false}).Error; err != nil {
		return err
	}
	// 口令变了，所有会话都必须作废——包括当前这一个。
	// 只踢其他会话会让「旧令牌 + 旧密码」在改密后继续有效一个 TTL，等于改密
	// 没改；前端收到成功响应后跳登录页重新认证，代价只是多一次输入。
	// sessionID 因此不再使用，保留在签名里是为了不动调用方。
	_ = sessionID
	return s.RevokeUserSessions(ctx, userID)
}

// ValidatePassword 暴露密码强度校验，供 cnauth 的自助注册复用。
func (s *Service) ValidatePassword(ctx context.Context, pw string) error {
	return s.checkPasswordPolicy(ctx, pw)
}

func (s *Service) checkPasswordPolicy(ctx context.Context, pw string) error {
	minLen := s.cfg.Security.PasswordMinLen
	if minLen < 8 {
		minLen = 8
	}
	level := s.cfg.Security.PasswordStrength
	var upper, lower, digit, special bool
	for _, r := range pw {
		switch {
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= '0' && r <= '9':
			digit = true
		default:
			special = true
		}
	}
	if len([]rune(pw)) < minLen {
		return errs.BadRequest(i18n.Tf(ctx, "密码长度至少 {0} 位", minLen))
	}
	kinds := 0
	for _, b := range []bool{upper, lower, digit, special} {
		if b {
			kinds++
		}
	}
	if level >= 2 && (!digit || !(upper || lower)) {
		return errs.BadRequest("密码需同时包含字母与数字")
	}
	if level >= 3 && kinds < 4 {
		return errs.BadRequest("密码需包含大写字母、小写字母、数字与特殊符号")
	}
	return nil
}
