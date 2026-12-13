package registry

import (
	"crypto/subtle"
	"errors"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/platform/httpx"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/response"
)

// Handler 服务注册与发现接口。
type Handler struct {
	svc   *Service
	token string
}

// NewHandler 创建处理器。
func NewHandler(svc *Service, token string) *Handler {
	return &Handler{svc: svc, token: token}
}

// Services 服务目录。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Services
// @Tags 业务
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
// @Router /api/v1/gov/services [get]
// KE:SWAGGER-END
func (h *Handler) Services(c *gin.Context) {
	list, err := h.svc.ListServices(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "读取服务目录失败"))
		return
	}
	response.OK(c, gin.H{"list": list})
}

// CreateService 新建服务。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary CreateService
// @Tags 业务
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
// @Router /api/v1/gov/services [post]
// KE:SWAGGER-END
func (h *Handler) CreateService(c *gin.Context) {
	var in ServiceInput
	if !httpx.BindJSON(c, &in) {
		return
	}
	row, err := h.svc.CreateService(c.Request.Context(), in)
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "创建服务失败"))
		return
	}
	middleware.AuditInfo(c, "服务治理", "新增服务 "+row.Name)
	response.Created(c, row)
}

// UpdateService 更新服务。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary UpdateService
// @Tags 业务
// @Accept json
// @Produce json
// @Param id path string true "id"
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
// @Router /api/v1/gov/services/{id} [put]
// KE:SWAGGER-END
func (h *Handler) UpdateService(c *gin.Context) {
	var in ServiceInput
	if !httpx.BindJSON(c, &in) {
		return
	}
	row, err := h.svc.UpdateService(c.Request.Context(), c.Param("id"), in)
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "更新服务失败"))
		return
	}
	middleware.AuditInfo(c, "服务治理", "编辑服务 "+row.Name)
	response.OK(c, row)
}

// DeleteService 删除服务。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary DeleteService
// @Tags 业务
// @Accept json
// @Produce json
// @Param id path string true "id"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/gov/services/{id} [delete]
// KE:SWAGGER-END
func (h *Handler) DeleteService(c *gin.Context) {
	if err := h.svc.DeleteService(c.Request.Context(), c.Param("id")); err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "删除服务失败"))
		return
	}
	middleware.AuditInfo(c, "服务治理", "删除服务")
	response.OK(c, gin.H{"deleted": true})
}

// Instances 实例列表。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Instances
// @Tags 业务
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
// @Router /api/v1/gov/instances [get]
// KE:SWAGGER-END
func (h *Handler) Instances(c *gin.Context) {
	list, err := h.svc.ListInstances(c.Request.Context(), c.Query("service"), c.Query("status"))
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "读取实例列表失败"))
		return
	}
	response.OK(c, gin.H{"list": list})
}

// SetStatus 摘流 / 恢复。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary SetStatus
// @Tags 业务
// @Accept json
// @Produce json
// @Param id path string true "id"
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
// @Router /api/v1/gov/instances/{id}/status [put]
// KE:SWAGGER-END
func (h *Handler) SetStatus(c *gin.Context) {
	var body struct {
		Status string `json:"status" binding:"required,oneof=online draining offline"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.Fail(c, errs.Validation("状态只能是 online / draining / offline"))
		return
	}
	if err := h.svc.SetStatus(c.Request.Context(), c.Param("id"), body.Status); err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "修改实例状态失败"))
		return
	}
	action := "实例摘流"
	if body.Status == "online" {
		action = "实例恢复"
	}
	middleware.AuditInfo(c, "服务治理", action)
	response.OK(c, gin.H{"status": body.Status})
}

// Versions 版本分布。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Versions
// @Tags 业务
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
// @Router /api/v1/gov/versions [get]
// KE:SWAGGER-END
func (h *Handler) Versions(c *gin.Context) {
	list, err := h.svc.Versions(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "读取版本分布失败"))
		return
	}
	response.OK(c, gin.H{"list": list})
}

// Register 实例注册（内部令牌鉴权）。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Register
// @Tags 业务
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
// @Router /api/v1/gov/instances/register [post]
// KE:SWAGGER-END
func (h *Handler) Register(c *gin.Context) {
	var in RegisterInput
	if !httpx.BindJSON(c, &in) {
		return
	}
	row, err := h.svc.Register(c.Request.Context(), in)
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "注册实例失败"))
		return
	}
	response.OK(c, row)
}

// Heartbeat 实例心跳（内部令牌鉴权）。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Heartbeat
// @Tags 业务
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
// @Router /api/v1/gov/instances/heartbeat [post]
// KE:SWAGGER-END
func (h *Handler) Heartbeat(c *gin.Context) {
	var in RegisterInput
	if !httpx.BindJSON(c, &in) {
		return
	}
	if err := h.svc.Heartbeat(c.Request.Context(), in); err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "心跳失败"))
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Deregister 实例主动下线（内部令牌鉴权）。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Deregister
// @Tags 业务
// @Accept json
// @Produce json
// @Param id path string true "id"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Router /api/v1/gov/instances/{id} [delete]
// KE:SWAGGER-END
func (h *Handler) Deregister(c *gin.Context) {
	instanceID := c.Param("id")
	if err := h.svc.DeregisterScoped(c.Request.Context(), c.Query("service"), instanceID); err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "注销实例失败"))
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Drain 让实例自我摘流（内部令牌鉴权）。
//
// 进程停机前自己调用：把 status 改成 draining，数据面下一次拉快照就不再
// 往这台发新请求，而在途请求照常跑完。用 POST 而不是 PUT status：
// 这条路径不经过用户会话，只能按实例自报的身份操作，不能按主键改别人。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Drain
// @Tags 业务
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
// @Router /api/v1/gov/instances/drain [post]
// KE:SWAGGER-END
func (h *Handler) Drain(c *gin.Context) {
	var body struct {
		Service    string `json:"service"`
		InstanceID string `json:"instanceId" binding:"required"`
	}
	if !httpx.BindJSON(c, &body) {
		return
	}
	if err := h.svc.MarkDraining(c.Request.Context(), body.Service, body.InstanceID); err != nil {
		_ = c.Error(err)
		response.Fail(c, wrapErr(err, "实例摘流失败"))
		return
	}
	response.OK(c, gin.H{"status": "draining", "instanceId": body.InstanceID})
}

// internalOnly 校验内部令牌。注册与心跳是给业务进程调的，不能走用户会话。
func (h *Handler) internalOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		if h.token == "" {
			c.Next()
			return
		}
		if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-Internal-Token")), []byte(h.token)) != 1 {
			c.Abort()
			response.Fail(c, errs.Unauthorized("内部令牌无效"))
			return
		}
		c.Next()
	}
}

func wrapErr(err error, msg string) error {
	var e *errs.Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errs.NotFound("记录不存在")
	}
	return errs.Internal(msg).WithCause(err)
}
