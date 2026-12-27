package auth

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
	"gorm.io/gorm"
)

// defaultSignupRoleID 是通用自助注册默认关联的普通用户角色。
const defaultSignupRoleID = "r_user"

// signupUsernamePattern 与 cnauth 注册保持一致：字母开头，允许字母/数字/下划线/连字符。
var signupUsernamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{2,31}$`)

// SignupInput 通用账号自助注册入参。
//
// 不依赖短信或邮箱验证码；开启 security.captcha_enabled 时需要提交图形验证码。
type SignupInput struct {
	Username    string `json:"username" binding:"required,min=3,max=32" label:"用户名"`
	Password    string `json:"password" binding:"required,min=6,max=64" label:"密码"`
	Nickname    string `json:"nickname" binding:"omitempty,max=64" label:"昵称"`
	Email       string `json:"email" binding:"omitempty,email,max=128" label:"邮箱"`
	CaptchaID   string `json:"captchaId"`
	CaptchaCode string `json:"captchaCode"`
}

// Signup 通用账号自助注册：校验用户名/口令/唯一性后创建普通用户并直接签发登录态。
//
// 由 security.self_register_enabled 控制是否开放（默认关闭）；不依赖 cnauth 模块。
// 新用户固定关联角色 r_user，避免出现无角色的权限灰区。
func (s *Service) Signup(ctx context.Context, in *SignupInput, meta ClientMeta) (*TokenPair, *UserInfo, error) {
	if !s.currentConfig().Security.SelfRegisterEnabled {
		return nil, nil, errs.Forbidden(i18n.Tf(ctx, "自助注册未开放"))
	}
	if s.currentConfig().Security.CaptchaEnabled {
		if !s.captcha.Peek(in.CaptchaID, in.CaptchaCode) {
			return nil, nil, errs.BadRequest(i18n.Tf(ctx, "验证码错误或已过期"))
		}
		defer s.captcha.Drop(in.CaptchaID)
	}

	username := strings.TrimSpace(in.Username)
	if !signupUsernamePattern.MatchString(username) {
		return nil, nil, errs.Validation(i18n.Tf(ctx, "用户名需以字母开头，仅含字母、数字、下划线或连字符，长度 3-32"))
	}
	if err := s.ValidatePassword(ctx, in.Password); err != nil {
		return nil, nil, err
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	nickname := strings.TrimSpace(in.Nickname)
	if nickname == "" {
		nickname = username
	}

	// 先查重再建号，给出明确 409；数据库唯一约束仍负责兜住并发窗口。
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.User{}).
		Where("LOWER(username) = ?", strings.ToLower(username)).Count(&n).Error; err != nil {
		return nil, nil, err
	}
	if n > 0 {
		return nil, nil, errs.Conflict(i18n.Tf(ctx, "用户名已存在"))
	}
	if email != "" {
		if err := s.db.WithContext(ctx).Model(&model.User{}).
			Where("LOWER(email) = ?", email).Count(&n).Error; err != nil {
			return nil, nil, err
		}
		if n > 0 {
			return nil, nil, errs.Conflict(i18n.Tf(ctx, "邮箱已被使用"))
		}
	}

	hash, err := authn.HashPassword(in.Password)
	if err != nil {
		return nil, nil, err
	}
	u := &model.User{
		Username: username, Password: hash, Nickname: nickname, Email: email,
		Status: model.StatusEnabled, Locale: "zh-CN", Timezone: "Asia/Shanghai",
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var role model.Role
		if err := tx.Where("id = ?", defaultSignupRoleID).First(&role).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errs.Internal(i18n.Tf(ctx, "系统默认角色 r_user 未初始化"))
			}
			return err
		}
		if err := tx.Create(u).Error; err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate") {
				return errs.Conflict(i18n.Tf(ctx, "用户名已存在"))
			}
			return err
		}
		if err := tx.Create(&model.UserRole{UserID: u.ID, RoleID: role.ID}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if s.authz != nil {
		s.authz.Invalidate(ctx)
	}
	pair, info, err := s.SignIn(ctx, u, meta)
	if err != nil {
		return nil, nil, err
	}
	return pair, info, nil
}
