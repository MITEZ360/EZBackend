package routemanage

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/platform/httpx"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
	"github.com/MITEZ360/tenon/pkg/response"
)

// Handler 路由管理接口。
type Handler struct{ svc *Service }

// NewHandler 创建路由管理处理器。
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// List 路由目录分页。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary List
// @Tags 运维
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
// @Router /api/v1/routes [get]
// KE:SWAGGER-END
func (h *Handler) List(c *gin.Context) {
	p := query.Parse(c)
	page := h.svc.List(Query{
		Page:     p.Page,
		PageSize: p.PageSize,
		Keyword:  p.Keyword,
		Method:   c.Query("method"),
		Group:    c.Query("group"),
		Kind:     c.Query("kind"),
	}, baseURL(c))
	response.OK(c, page)
}

// baseURL 用于拼接示例里的完整地址。优先采用反向代理传入的协议，
// 否则按是否 TLS 推断；路径不带前缀，示例直接拼 /api/v1/...
func baseURL(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if proto := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")); proto != "" {
		scheme = strings.Split(proto, ",")[0]
	}
	host := c.Request.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

// Policies 返回接口清单与当前鉴权方式（含代码默认值）。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Policies
// @Tags 运维
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/routes/policies [get]
// KE:SWAGGER-END
func (h *Handler) Policies(c *gin.Context) {
	rows := h.svc.Policies()
	out := gin.H{"list": rows, "total": len(rows)}
	var fixed, override, stale int
	for _, r := range rows {
		if r.Fixed {
			fixed++
		}
		if r.Source != "default" && !r.Stale {
			override++
		}
		if r.Stale {
			stale++
		}
	}
	out["fixed"], out["override"], out["stale"] = fixed, override, stale
	response.OK(c, out)
}

// SetPolicy 修改某条接口的鉴权方式。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary SetPolicy
// @Tags 运维
// @Accept json
// @Produce json
// @Param body body SetInput true "鉴权方式"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/routes/policies [put]
// KE:SWAGGER-END
func (h *Handler) SetPolicy(c *gin.Context) {
	var in SetInput
	if !httpx.BindJSON(c, &in) {
		return
	}
	if err := h.svc.SetPolicy(c.Request.Context(), in, middleware.Username(c)); err != nil {
		response.Fail(c, err)
		return
	}
	middleware.AuditInfo(c, "路由管理", "调整接口鉴权 "+in.Method+" "+in.Path+" → "+in.Kind)
	response.OK(c, gin.H{"message": "已生效"})
}

// ResetPolicy 恢复接口的默认鉴权方式。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary ResetPolicy
// @Tags 运维
// @Accept json
// @Produce json
// @Param method query string true "方法"
// @Param path query string true "路径"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/routes/policies [delete]
// KE:SWAGGER-END
func (h *Handler) ResetPolicy(c *gin.Context) {
	method, path := c.Query("method"), c.Query("path")
	if method == "" || path == "" {
		response.Fail(c, errs.BadRequest("缺少 method 或 path"))
		return
	}
	if err := h.svc.ResetPolicy(c.Request.Context(), method, path, middleware.Username(c)); err != nil {
		response.Fail(c, err)
		return
	}
	middleware.AuditInfo(c, "路由管理", "恢复默认鉴权 "+method+" "+path)
	response.OK(c, gin.H{"message": "已恢复默认"})
}
