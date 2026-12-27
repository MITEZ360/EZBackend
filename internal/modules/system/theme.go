package system

import (
	"context"
	"errors"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/httpx"
	"github.com/MITEZ360/tenon/internal/platform/uipref"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/response"
)

// 系统默认外观。
//
// 外观分两层：管理员在这里配一份系统默认，用户可以在自己的账号里覆盖。
// 存在 sys_config 而不是新开一张表，是因为它本来就是「一条可公开的站点级
// 参数」——复用现有参数模块的公开下发通道，登录页不必登录就能按默认配色渲染。

// DefaultTheme 读系统默认外观，未配置时返回空串。
func (s *ConfigService) DefaultTheme(ctx context.Context) (string, error) {
	var c model.SysConfig
	// 软删过的记录也算「已存在」：唯一索引不区分删除标记，漏掉它会在重建时冲突
	err := s.db.WithContext(ctx).Unscoped().First(&c, "config_key = ?", uipref.Key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if c.DeletedAt.Valid {
		return "", nil
	}
	return c.Value, nil
}

// SetDefaultTheme 保存系统默认外观；已存在则覆盖，软删过则恢复。
func (s *ConfigService) SetDefaultTheme(ctx context.Context, raw string) (string, error) {
	normalized, err := uipref.NormalizeTheme(raw)
	if err != nil {
		return "", errs.BadRequest(uipref.Message(err))
	}
	var c model.SysConfig
	err = s.db.WithContext(ctx).Unscoped().First(&c, "config_key = ?", uipref.Key).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c = model.SysConfig{
			Key:    uipref.Key,
			Value:  normalized,
			Name:   "系统默认外观",
			Group:  "ui",
			Public: true,
			Remark: "管理员统一配置的界面外观，用户可在个人主题设置里覆盖",
		}
		if err := s.db.WithContext(ctx).Create(&c).Error; err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	default:
		// public 一并写回 true：这条参数必须公开，登录页的配色靠它
		if err := s.db.WithContext(ctx).Unscoped().Model(&model.SysConfig{}).
			Where("id = ?", c.ID).
			Updates(map[string]any{"value": normalized, "public": true, "deleted_at": nil}).Error; err != nil {
			return "", err
		}
	}
	// 公开配置带 5 分钟缓存，不失效的话管理员改完自己看得到、别人要等
	s.invalidate(ctx, true)
	return normalized, nil
}

// ClearDefaultTheme 清除系统默认外观，全体未自定义的用户回落到出厂配色。
// 内置参数不能删除，因此把值清空并保留登记行。
func (s *ConfigService) ClearDefaultTheme(ctx context.Context) error {
	err := s.db.WithContext(ctx).Model(&model.SysConfig{}).
		Where("config_key = ?", uipref.Key).
		Updates(map[string]any{"value": "", "public": true}).Error
	if err != nil {
		return err
	}
	s.invalidate(ctx, true)
	return nil
}

// ThemeHandler 系统默认外观接口。
type ThemeHandler struct{ svc *ConfigService }

// NewThemeHandler 创建外观处理器。
func NewThemeHandler(svc *ConfigService) *ThemeHandler { return &ThemeHandler{svc: svc} }

// ThemeInput 系统默认外观入参。
type ThemeInput struct {
	// Theme 是外观 JSON 文本，与 PUT /auth/preferences 里个人偏好同形
	Theme string `json:"theme" binding:"required,max=512" label:"主题"`
}

// Get 当前系统默认外观；未配置时 theme 为空串。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Get
// @Tags 配置
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/theme/default [get]
// KE:SWAGGER-END
func (h *ThemeHandler) Get(c *gin.Context) {
	theme, err := h.svc.DefaultTheme(c.Request.Context())
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"theme": theme})
}

// Save 保存系统默认外观。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Save
// @Tags 配置
// @Accept json
// @Produce json
// @Param body body map[string]interface{} false "请求参数"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/theme/default [put]
// KE:SWAGGER-END
func (h *ThemeHandler) Save(c *gin.Context) {
	var in ThemeInput
	if !httpx.BindJSON(c, &in) {
		return
	}
	theme, err := h.svc.SetDefaultTheme(c.Request.Context(), in.Theme)
	if err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"theme": theme})
}

// Reset 清除系统默认外观。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Reset
// @Tags 配置
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/theme/default [delete]
// KE:SWAGGER-END
func (h *ThemeHandler) Reset(c *gin.Context) {
	if err := h.svc.ClearDefaultTheme(c.Request.Context()); err != nil {
		response.Fail(c, err)
		return
	}
	response.OK(c, gin.H{"message": "已清除系统默认外观"})
}
