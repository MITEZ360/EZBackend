package auth

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/uipref"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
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
	return &Profile{User: info, Menus: menus, Editable: s.profileEditable(ctx)}, nil
}

// boolSysConfig 读取布尔系统参数；未配置或值非法时回落到默认值 true。
func (s *Service) boolSysConfig(ctx context.Context, key string) bool {
	if s.sysCfg == nil {
		return true
	}
	raw, ok := s.sysCfg.Get(ctx, key)
	if !ok || strings.TrimSpace(raw) == "" {
		return true
	}
	v, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return true
	}
	return v
}

// profileEditable 个人资料自助修改范围由参数配置 profile.* 控制。
func (s *Service) profileEditable(ctx context.Context) ProfileEditable {
	return ProfileEditable{
		Avatar:   s.boolSysConfig(ctx, "profile.avatar_editable"),
		Nickname: s.boolSysConfig(ctx, "profile.nickname_editable"),
		RealName: s.boolSysConfig(ctx, "profile.real_name_editable"),
		Email:    s.boolSysConfig(ctx, "profile.email_editable"),
		Phone:    s.boolSysConfig(ctx, "profile.phone_editable"),
		Gender:   s.boolSysConfig(ctx, "profile.gender_editable"),
	}
}

// validAvatarURL 只允许清空、站内相对路径或 http(s) 地址，挡住 data:/javascript: 等协议。
func validAvatarURL(v string) bool {
	if v == "" {
		return true
	}
	return strings.HasPrefix(v, "/") ||
		strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://")
}

// UpdateProfile 按系统参数允许的范围更新个人资料；只处理请求里显式提交的字段。
func (s *Service) UpdateProfile(ctx context.Context, userID string, in *UpdateProfileInput) error {
	if in == nil {
		return errs.BadRequest("没有需要更新的资料")
	}
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", userID).Error; err != nil {
		return errs.NotFound("用户不存在")
	}
	rules := s.profileEditable(ctx)
	updates := map[string]any{}
	touched := false

	if in.Nickname != nil {
		touched = true
		v := strings.TrimSpace(*in.Nickname)
		if v == "" {
			return errs.BadRequest("昵称不能为空")
		}
		if v != user.Nickname {
			if !rules.Nickname {
				return errs.Forbidden("当前不允许修改昵称")
			}
			updates["nickname"] = v
		}
	}
	if in.RealName != nil {
		touched = true
		v := strings.TrimSpace(*in.RealName)
		if v != user.RealName {
			if !rules.RealName {
				return errs.Forbidden("当前不允许修改姓名")
			}
			updates["real_name"] = v
		}
	}
	if in.Email != nil {
		touched = true
		v := strings.ToLower(strings.TrimSpace(*in.Email))
		if v != strings.ToLower(user.Email) {
			if !rules.Email {
				return errs.Forbidden("当前不允许修改邮箱")
			}
			updates["email"] = v
		}
	}
	if in.Phone != nil {
		touched = true
		v := strings.TrimSpace(*in.Phone)
		if v != user.Phone {
			if !rules.Phone {
				return errs.Forbidden("当前不允许修改手机号")
			}
			updates["phone"] = v
		}
	}
	if in.Avatar != nil {
		touched = true
		v := strings.TrimSpace(*in.Avatar)
		if v != user.Avatar {
			if !rules.Avatar {
				return errs.Forbidden("当前不允许修改头像")
			}
			if !validAvatarURL(v) {
				return errs.BadRequest("头像地址无效")
			}
			updates["avatar"] = v
		}
	}
	if in.Gender != nil {
		touched = true
		if *in.Gender != user.Gender {
			if !rules.Gender {
				return errs.Forbidden("当前不允许修改性别")
			}
			updates["gender"] = *in.Gender
		}
	}
	if !touched {
		return errs.BadRequest("没有需要更新的资料")
	}
	if len(updates) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", userID).Updates(updates).Error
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
	policy := authn.PasswordPolicy{
		MinLen: s.currentConfig().Security.PasswordMinLen,
		Level:  s.currentConfig().Security.PasswordStrength,
	}
	switch v, minLen := policy.Check(pw); v {
	case authn.ViolationTooShort:
		return errs.BadRequest(i18n.Tf(ctx, "密码长度至少 {0} 位", minLen))
	case authn.ViolationNeedLetterDigit:
		return errs.BadRequest("密码需同时包含字母与数字")
	case authn.ViolationNeedAllKinds:
		return errs.BadRequest("密码需包含大写字母、小写字母、数字与特殊符号")
	}
	return nil
}
