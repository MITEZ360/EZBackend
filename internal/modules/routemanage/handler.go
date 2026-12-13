package routemanage

import (
	"sort"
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
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /api/v1/routes/policies [get]
// KE:SWAGGER-END
func (h *Handler) Policies(c *gin.Context) {
	all := h.svc.Policies()
	p := query.Parse(c)

	// 统计与分组枚举基于全量：它们回答「一共多少条固定 / 被覆盖 / 已失效」，
	// 不是当前页的分布。按页统计会让数字随翻页跳动，分组下拉也会随筛选收窄，
	// 用户一旦筛过一个组就再也选不回来。
	var fixed, override, stale int
	groupCounts := map[string]int{}
	for _, r := range all {
		if r.Fixed {
			fixed++
		}
		if r.Source != "default" && !r.Stale {
			override++
		}
		if r.Stale {
			stale++
		}
		if r.Group != "" {
			groupCounts[r.Group]++
		}
	}
	groups := make([]groupCount, 0, len(groupCounts))
	for name, n := range groupCounts {
		groups = append(groups, groupCount{Name: name, Count: n})
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })

	rows := filterPolicies(all, p)
	total := int64(len(rows))
	response.PageOKWith(c, slicePage(rows, p.Page, p.PageSize), total, p.Page, p.PageSize,
		map[string]any{
			"groups": groups, "fixed": fixed, "override": override, "stale": stale,
		})
}

// groupCount 是分组下拉的一项：组名 + 该组接口数。
//
// 带 count 而不是纯字符串：运维最先想知道的是「哪个组最需要收紧」，
// 一个纯枚举列表回答不了这个问题。
type groupCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// filterPolicies 应用关键词与三个精确筛选。
//
// 之前这个接口收下前端的 page/page_size/keyword/method/group/kind 却全部忽略，
// 返回整表——前端的筛选与翻页都是空转。既然前端按统一约定发参数，后端就得按
// 统一约定消费，否则「统一」只是单边的。
func filterPolicies(rows []PolicyRow, p *query.Params) []PolicyRow {
	method, group, kind := p.Filters["method"], p.Filters["group"], p.Filters["kind"]
	kw := strings.ToLower(p.Keyword)
	out := make([]PolicyRow, 0, len(rows))
	for _, r := range rows {
		if method != "" && !strings.EqualFold(r.Method, method) {
			continue
		}
		if group != "" && r.Group != group {
			continue
		}
		if kind != "" && r.Kind != kind {
			continue
		}
		if kw != "" && !strings.Contains(strings.ToLower(r.Path+" "+r.Perm+" "+r.Module), kw) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// slicePage 按页切片；越界返回空切片而不是 nil，保证 JSON 是 [] 而不是 null。
func slicePage(rows []PolicyRow, page, size int) []PolicyRow {
	start := (page - 1) * size
	if start >= len(rows) || size <= 0 {
		return []PolicyRow{}
	}
	return rows[start:min(start+size, len(rows))]
}

// SetPolicy 修改某条接口的鉴权方式。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary SetPolicy
// @Tags 运维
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
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 429 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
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
