package govconfig

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/platform/database"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/response"
)

// StoreHandler 业务配置中心接口。
type StoreHandler struct {
	svc *ConfigStore
	// defaultEnv 是治理面进程自身的 app.env，界面默认选中它。
	defaultEnv string
}

// NewStoreHandler 创建处理器。
func NewStoreHandler(svc *ConfigStore, defaultEnv string) *StoreHandler {
	return &StoreHandler{svc: svc, defaultEnv: strings.ToLower(strings.TrimSpace(defaultEnv))}
}

// Envs 已使用的环境列表。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Envs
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
// @Router /api/v1/gov/config/envs [get]
// KE:SWAGGER-END
func (h *StoreHandler) Envs(c *gin.Context) {
	list, err := h.svc.Envs(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "读取环境列表失败"))
		return
	}
	response.OK(c, gin.H{"list": list, "current": h.defaultEnv})
}

// Namespaces 命名空间列表。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Namespaces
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
// @Router /api/v1/gov/config/namespaces [get]
// KE:SWAGGER-END
func (h *StoreHandler) Namespaces(c *gin.Context) {
	list, err := h.svc.Namespaces(c.Request.Context())
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "读取命名空间失败"))
		return
	}
	response.OK(c, gin.H{"list": list})
}

// CreateNamespace 新建命名空间。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary CreateNamespace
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
// @Router /api/v1/gov/config/namespaces [post]
// KE:SWAGGER-END
func (h *StoreHandler) CreateNamespace(c *gin.Context) {
	var in NamespaceInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.Fail(c, errs.BindError(err))
		return
	}
	row, err := h.svc.CreateNamespace(c.Request.Context(), in)
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "创建命名空间失败"))
		return
	}
	middleware.AuditInfo(c, "配置中心", "新增命名空间 "+row.Namespace)
	response.Created(c, row)
}

// DeleteNamespace 删除命名空间。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary DeleteNamespace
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
// @Router /api/v1/gov/config/namespaces/{id} [delete]
// KE:SWAGGER-END
func (h *StoreHandler) DeleteNamespace(c *gin.Context) {
	if err := h.svc.DeleteNamespace(c.Request.Context(), c.Param("id")); err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "删除命名空间失败"))
		return
	}
	middleware.AuditInfo(c, "配置中心", "删除命名空间")
	response.OK(c, gin.H{"deleted": true})
}

// Items 配置项列表。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Items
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
// @Router /api/v1/gov/config/items [get]
// KE:SWAGGER-END
func (h *StoreHandler) Items(c *gin.Context) {
	list, err := h.svc.Items(c.Request.Context(), c.Query("namespace"), c.Query("env"))
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "读取配置项失败"))
		return
	}
	response.OK(c, gin.H{"list": list})
}

// SaveItems 批量保存配置项。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary SaveItems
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
// @Router /api/v1/gov/config/items [post]
// KE:SWAGGER-END
func (h *StoreHandler) SaveItems(c *gin.Context) {
	var body struct {
		Namespace string      `json:"namespace" binding:"required"`
		Env       string      `json:"env"`
		Items     []ItemInput `json:"items" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.Fail(c, errs.BindError(err))
		return
	}
	if err := h.svc.SaveItems(c.Request.Context(), body.Namespace, body.Env, body.Items, c.GetString("username")); err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "保存配置失败"))
		return
	}
	middleware.AuditInfo(c, "配置中心", "保存配置 "+auditTarget(body.Namespace, body.Env))
	response.OK(c, gin.H{"saved": len(body.Items)})
}

// DeleteItem 删除配置项。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary DeleteItem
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
// @Router /api/v1/gov/config/items/{id} [delete]
// KE:SWAGGER-END
func (h *StoreHandler) DeleteItem(c *gin.Context) {
	if err := h.svc.DeleteItem(c.Request.Context(), c.Param("id")); err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "删除配置项失败"))
		return
	}
	middleware.AuditInfo(c, "配置中心", "删除配置项")
	response.OK(c, gin.H{"deleted": true})
}

// Publish 发布命名空间。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Publish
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
// @Router /api/v1/gov/config/publish [post]
// KE:SWAGGER-END
func (h *StoreHandler) Publish(c *gin.Context) {
	var body struct {
		Namespace string `json:"namespace" binding:"required"`
		Env       string `json:"env"`
		Note      string `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.Fail(c, errs.BindError(err))
		return
	}
	rel, err := h.svc.Publish(c.Request.Context(), body.Namespace, body.Env, c.GetString("username"), body.Note)
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "发布配置失败"))
		return
	}
	middleware.AuditInfo(c, "配置中心", "发布 "+auditTarget(body.Namespace, body.Env)+" r"+strconv.FormatInt(rel.Revision, 10))
	response.OK(c, rel)
}

// Releases 发布历史。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Releases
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
// @Router /api/v1/gov/config/releases [get]
// KE:SWAGGER-END
func (h *StoreHandler) Releases(c *gin.Context) {
	list, err := h.svc.Releases(c.Request.Context(), c.Query("namespace"), c.Query("env"))
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "读取发布记录失败"))
		return
	}
	response.OK(c, gin.H{"list": list})
}

// Rollback 回滚配置。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary Rollback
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
// @Router /api/v1/gov/config/releases/{id}/rollback [post]
// KE:SWAGGER-END
func (h *StoreHandler) Rollback(c *gin.Context) {
	rel, err := h.svc.Rollback(c.Request.Context(), c.Param("id"), c.GetString("username"))
	if err != nil {
		_ = c.Error(err)
		response.Fail(c, database.WrapErr(err, "回滚配置失败"))
		return
	}
	middleware.AuditInfo(c, "配置中心", "回滚配置 r"+strconv.FormatInt(rel.Revision, 10))
	response.OK(c, rel)
}

// auditTarget 生成审计日志里的操作对象：基础层只写命名空间，环境层带 @env。
func auditTarget(namespace, env string) string {
	if env = strings.ToLower(strings.TrimSpace(env)); env != "" {
		return namespace + "@" + env
	}
	return namespace
}
