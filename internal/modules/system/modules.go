package system

import (
	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/pkg/response"
)

// PublicModules 是本进程的运行期模块清单。
//
// 与构建期清单的分工：构建期决定产物里有哪些页面/路由，运行期决定这次部署
// 实际启用哪些（modules.enabled 可以在已编入的模块里再裁）。前端在挂载前
// 取一次，用 Product 识别发行版、用 Modules 决定页面与软调用是否可用。
type PublicModules struct {
	Product string   `json:"product"`
	Modules []string `json:"modules"`
}

// ModulesHandler 公开模块清单接口。
type ModulesHandler struct {
	modules []string
	product string
}

// NewModulesHandler 创建模块清单处理器。modules 按装配顺序传入，这里复制一份，
// 避免调用方后续改动影响响应。
func NewModulesHandler(modules []string, product string) *ModulesHandler {
	return &ModulesHandler{modules: append([]string(nil), modules...), product: product}
}

// List 返回运行时启用的模块。
//
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary List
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
// @Router /api/v1/public/modules [get]
// KE:SWAGGER-END
func (h *ModulesHandler) List(c *gin.Context) {
	response.OK(c, PublicModules{Product: h.product, Modules: h.modules})
}
