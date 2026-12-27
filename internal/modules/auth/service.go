// Package auth 认证与会话管理：登录、刷新令牌、登出、个人资料、动态口令、在线会话。
package auth

import (
	"context"
	"strings"
	"time"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/idgen"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/storage"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Service struct {
	db      *gorm.DB
	cache   cache.Cache
	jwt     *authn.Manager
	captcha *authn.Captcha
	pow     *authn.PoW
	cfg     *config.Config
	storage *storage.Manager
	log     *zap.Logger
	authz   *authz.Loader
	menuSvc modulekit.MenuProvider
	sysCfg  modulekit.SysConfigReader
	oauth   *oauthFlow
}

// NewService 创建认证服务。
func NewService(db *gorm.DB, c cache.Cache, jwtMgr *authn.Manager, captcha *authn.Captcha,
	cfg *config.Config, log *zap.Logger, al *authz.Loader, ms modulekit.MenuProvider,
	stores ...*storage.Manager) *Service {
	s := &Service{db: db, cache: c, jwt: jwtMgr, captcha: captcha, cfg: cfg, log: log, authz: al, menuSvc: ms}
	if len(stores) > 0 {
		s.storage = stores[0]
	}
	// PoW 复用缓存做挑战存储：Redis 时多实例共享，挑战天然跨实例有效
	s.pow = authn.NewPoW(c)
	s.oauth = newOAuthFlow(s)
	return s
}

// SetSysConfig 注入系统参数读取能力（个人资料自助修改开关等）。
func (s *Service) SetSysConfig(r modulekit.SysConfigReader) { s.sysCfg = r }

// currentConfig 取当前配置快照；配置中心热更新后服务仍读取最新值。
// 单测直接构造 Service 且未加载全局配置时回退到构造时传入的配置。
func (s *Service) currentConfig() *config.Config {
	if c := config.Get(); c != nil {
		return c
	}
	return s.cfg
}

// siteName 取参数配置的站点名称（site.name），未配置时回落 app.name。
// 页面标题与登录页品牌名以参数配置为准，不再写死在前端产物里。
func (s *Service) siteName(ctx context.Context) string {
	if s.sysCfg != nil {
		if v, ok := s.sysCfg.Get(ctx, "site.name"); ok {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
	}
	return strings.TrimSpace(s.currentConfig().App.Name)
}

// 客户端环境、登录用户视图与令牌对是跨模块契约，实体定义在 platform/authn。
// 这里保留别名：模块内与接口文档继续写 auth.ClientMeta，但不产生第二套类型，
// 第三方登录模块引用 authn 即可，无需 import 本包。
type (
	ClientMeta = authn.ClientMeta
	UserInfo   = authn.UserInfo
	TokenPair  = authn.TokenPair
)

// LoginInput 登录入参。
type LoginInput struct {
	Username    string `json:"username" binding:"required,min=2,max=32" label:"用户名"`
	Password    string `json:"password" binding:"required,min=6,max=64" label:"密码"`
	CaptchaID   string `json:"captchaId"`
	CaptchaCode string `json:"captchaCode"`
	// POWChallenge/POWNonce 是工作量证明解答；失败次数到阈值后必填。
	POWChallenge string `json:"powChallenge"`
	POWNonce     int64  `json:"powNonce"`
	TOTPCode     string `json:"totpCode"`
	// RecoveryCode 恢复码，与 TOTPCode 二选一；手机丢失时使用。
	RecoveryCode string `json:"recoveryCode"`
}

// 两步验证相关业务码，前端据此区分登录步骤而不是靠文案匹配。
const (
	CodeTOTPRequired    = 40104 // 该账号已开启两步验证，需要补充动态码
	CodeTOTPInvalid     = 40105 // 动态码错误
	CodeRecoveryInvalid = 40106 // 恢复码错误或已使用
)

// ProfileEditable 当前系统允许用户自助修改的资料项。
type ProfileEditable struct {
	Avatar   bool `json:"avatar"`
	Nickname bool `json:"nickname"`
	RealName bool `json:"realName"`
	Email    bool `json:"email"`
	Phone    bool `json:"phone"`
	Gender   bool `json:"gender"`
}

// Profile 个人中心数据。
type Profile struct {
	User     *UserInfo       `json:"user"`
	Menus    []*model.Menu   `json:"menus"`
	Editable ProfileEditable `json:"editable"`
}

type rolePerm struct {
	roles []string
	perms []string
	super bool
}

// loadRolesAndPerms 查询用户角色码与权限点。
func (s *Service) loadRolesAndPerms(ctx context.Context, user *model.User) ([]model.Role, []string, rolePerm, error) {
	var roles []model.Role
	err := s.db.WithContext(ctx).
		Table("sys_role AS r").
		Select("r.*").
		Joins("JOIN sys_user_role AS ur ON ur.role_id = r.id").
		Where("ur.user_id = ? AND r.deleted_at IS NULL", user.ID).
		Find(&roles).Error
	if err != nil {
		return nil, nil, rolePerm{}, err
	}
	rp := rolePerm{super: user.IsSuper}
	ids := make([]string, 0, len(roles))
	for _, r := range roles {
		rp.roles = append(rp.roles, r.Code)
		ids = append(ids, r.ID)
	}
	if !user.IsSuper && len(ids) > 0 {
		var perms []string
		_ = s.db.WithContext(ctx).
			Table("sys_menu AS m").
			Distinct("m.perm").
			Joins("JOIN sys_role_menu AS rm ON rm.menu_id = m.id").
			Where("rm.role_id IN ? AND m.perm <> '' AND m.status = 1 AND m.deleted_at IS NULL", ids).
			Pluck("m.perm", &perms).Error
		rp.perms = perms
	}
	return roles, ids, rp, nil
}

func (s *Service) buildUserInfo(ctx context.Context, user *model.User) (*UserInfo, error) {
	roles, _, rp, err := s.loadRolesAndPerms(ctx, user)
	if err != nil {
		return nil, err
	}
	info := &UserInfo{
		ID: user.ID, Username: user.Username, Nickname: user.Nickname, RealName: user.RealName,
		Avatar: user.Avatar, Email: user.Email, Phone: user.Phone, DeptID: user.DeptID,
		IsSuper: user.IsSuper, TOTPEnabled: user.TOTPEnabled, PasswordReset: user.PasswordReset,
		Locale: user.Locale, Timezone: user.Timezone, Theme: user.Theme,
		Roles: rp.roles,
	}
	if user.LastLoginAt != nil {
		info.LastLoginAt = user.LastLoginAt.Format(time.RFC3339)
	}
	if user.IsSuper {
		info.Perms = []string{"*"}
	} else {
		info.Perms = rp.perms
	}
	if user.DeptID != "" {
		var dept model.Dept
		if err := s.db.WithContext(ctx).Select("name").First(&dept, "id = ?", user.DeptID).Error; err == nil {
			info.DeptName = dept.Name
		}
	}
	_ = roles
	return info, nil
}

// UpdateProfileInput 个人资料入参。
type UpdateProfileInput struct {
	Nickname *string `json:"nickname" binding:"omitempty,max=64" label:"昵称"`
	RealName *string `json:"realName" binding:"omitempty,max=64" label:"姓名"`
	Email    *string `json:"email" binding:"omitempty,email,max=128" label:"邮箱"`
	Phone    *string `json:"phone" binding:"omitempty,mobile" label:"手机号"`
	Avatar   *string `json:"avatar" binding:"omitempty,max=255" label:"头像"`
	Gender   *int8   `json:"gender" binding:"omitempty,oneof=0 1 2" label:"性别"`
}

// UpdatePreferencesInput 展示偏好入参，与资料更新分离，支持只改其一。
type UpdatePreferencesInput struct {
	Locale   string `json:"locale" binding:"omitempty,oneof=zh-CN en" label:"语言"`
	Timezone string `json:"timezone" binding:"omitempty,max=64" label:"时区"`
	// Theme 是外观偏好（基色、侧栏/顶栏风格、圆角、深色等）的 JSON 文本。
	// 用指针区分两种「没值」：nil 表示本次不改，空串表示清除个人偏好、
	// 回落到管理员配置的系统默认外观——恢复默认要走这条，不能被 omitempty 吞掉。
	Theme *string `json:"theme" binding:"omitempty,max=512" label:"主题"`
}

// ChangePasswordInput 修改密码入参。
type ChangePasswordInput struct {
	OldPassword string `json:"oldPassword" binding:"required" label:"原密码"`
	NewPassword string `json:"newPassword" binding:"required,min=8,max=64" label:"新密码"`
}

// TOTPSetupOutput 动态口令初始化结果。
// QRCode 是 PNG 的 data URI，前端直接渲染，不依赖外网二维码服务。
type TOTPSetupOutput struct {
	Secret string `json:"secret"`
	URL    string `json:"url"`
	QRCode string `json:"qrCode"`
}

// TOTPEnableOutput 启用结果。恢复码只在启用时明文返回一次，服务端仅存哈希。
type TOTPEnableOutput struct {
	RecoveryCodes []string `json:"recoveryCodes"`
}

// SessionInfo 在线会话信息。
type SessionInfo struct {
	ID         string    `json:"id"`
	IP         string    `json:"ip"`
	Location   string    `json:"location,omitempty"`
	Browser    string    `json:"browser"`
	OS         string    `json:"os"`
	UserAgent  string    `json:"userAgent"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	CreatedAt  time.Time `json:"createdAt"`
	Current    bool      `json:"current"`
}

// Verification 描述当前需要的人机校验。
type Verification struct {
	CaptchaRequired bool   `json:"captchaRequired"`
	POWRequired     bool   `json:"powRequired"`
	POWDifficulty   int    `json:"powDifficulty,omitempty"`
	POWChallenge    string `json:"powChallenge,omitempty"`
}

func newLoginLog(user *model.User, meta ClientMeta, status int8, msg string) *model.LoginLog {
	return &model.LoginLog{
		ID: idgen.Next(), UserID: user.ID, Username: user.Username, IP: meta.IP,
		Browser: meta.Browser, OS: meta.OS, Status: status, Message: msg, CreatedAt: time.Now(),
	}
}

func (s *Service) writeLoginLog(ctx context.Context, user *model.User, meta ClientMeta, status int8, msg string) {
	if err := s.db.WithContext(ctx).Create(newLoginLog(user, meta, status, msg)).Error; err != nil {
		s.log.Warn("写入登录日志失败", zap.Error(err))
	}
}
