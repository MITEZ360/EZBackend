package monitor

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/logger"
	"github.com/MITEZ360/tenon/pkg/telemetry"
	"github.com/MITEZ360/tenon/pkg/utils"
)

// 前端埋点接收。
//
// 前端没有「OTel 标准字段」可抄，事实标准是三件事：web-vitals 库的
// LCP/INP/CLS、window.onerror / unhandledrejection / 框架 errorHandler
// 三个错误钩子、以及 sendBeacon 这条传输通道。这里只做接收与归一，
// 不定义新的事件模型：type 只有四类，够用即可。
const (
	// frontendEventLimit 是单批事件上限。一次页面卸载最多几十条，
	// 超过这个数说明调用方在刷量，直接拒绝。
	frontendEventLimit = 50

	// frontendBodyLimit 是单批请求体上限：50 条事件正常不超过 50KB。
	frontendBodyLimit = 64 << 10

	frontendPageMaxLen    = 128
	frontendMessageMaxLen = 512
	frontendStackMaxLen   = 4096
)

// 允许的事件类型。白名单而不是自由字符串：标签基数由它决定，
// 放任意值进来等于让外部控制我们的指标基数。
var frontendEventTypes = map[string]struct{}{
	"error":     {},
	"pageview":  {},
	"web-vital": {},
	"event":     {},
}

// FrontendEvent 是单条前端事件。
//
// Page 由前端传路由模板（如 /system/user），不传完整 URL：后者带查询参数，
// 既会打爆标签基数，也可能泄漏用户输入。
type FrontendEvent struct {
	Type    string  `json:"type"`
	Name    string  `json:"name,omitempty"`
	Value   float64 `json:"value,omitempty"`
	Page    string  `json:"page,omitempty"`
	Message string  `json:"message,omitempty"`
	Stack   string  `json:"stack,omitempty"`
	// Kind 是错误种类：js / promise / vue / resource
	Kind    string `json:"kind,omitempty"`
	TraceID string `json:"traceId,omitempty"`
	// TS 是前端记录的毫秒时间戳，仅用于日志，不参与指标计算
	TS int64 `json:"ts,omitempty"`
}

// FrontendBatch 是批量上报体。批量而不是单条：页面卸载时一次 sendBeacon
// 发完，避免几十个请求。
type FrontendBatch struct {
	Events []FrontendEvent `json:"events"`
}

// ReceiveFrontendEvents 接收前端上报的事件。
//
// 匿名可调：登录页也可能白屏，要求登录等于把最需要的那类错误挡在门外。
// 代价是公开写入口，因此由 SensitiveRateLimit 单独限流，并在本函数内做
// 数量与长度约束。
// KE:SWAGGER-BEGIN 本接口注解由路由表自动生成，字段说明见 docs/api.md
// @Summary ReceiveFrontendEvents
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
// @Router /api/v1/frontend/events [post]
// KE:SWAGGER-END
func (h *Handler) ReceiveFrontendEvents(c *gin.Context) {
	// 只接受 JSON：sendBeacon 可能被跨站页面利用（CSRF 式塞垃圾），
	// 要求 Content-Type 能把「普通表单」这类顺手请求挡在解析之前。
	if ct := c.ContentType(); ct != "application/json" {
		c.Status(http.StatusNoContent)
		return
	}
	// 单批事件的合理体积是几十 KB，全局 32MB 的上限对它太宽：
	// 攻击者能用极少的请求消耗大量 JSON 解析 CPU。
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, frontendBodyLimit)

	var batch FrontendBatch
	if err := c.ShouldBindJSON(&batch); err != nil {
		c.Status(http.StatusNoContent)
		return
	}
	if len(batch.Events) == 0 || len(batch.Events) > frontendEventLimit {
		c.Status(http.StatusNoContent)
		return
	}

	log := logger.From(c.Request.Context())
	for _, e := range batch.Events {
		if _, ok := frontendEventTypes[e.Type]; !ok {
			continue
		}
		page := truncate(e.Page, frontendPageMaxLen)

		switch e.Type {
		case "error":
			kind := e.Kind
			if kind == "" {
				kind = "js"
			}
			telemetry.ObserveFrontendError(page, truncate(kind, 32))
			// 错误明细进日志：指标只能回答「多了没有」，回答不了「报什么错」。
			// 字段按语义约定的 exception.* 命名，采集端可直接套异常聚合规则；
			// page 与 frontend_trace_id 没有标准对应，保留自定义键。
			log.Warn("前端错误",
				zap.String("page", page),
				zap.String("exception.type", kind),
				zap.String("exception.message", truncate(e.Message, frontendMessageMaxLen)),
				zap.String("exception.stacktrace", truncate(e.Stack, frontendStackMaxLen)),
				zap.String("frontend_trace_id", truncate(e.TraceID, 64)))
		case "web-vital":
			telemetry.ObserveWebVital(truncate(e.Name, 32), e.Value)
		case "pageview":
			telemetry.ObserveFrontendEvent(e.Type, page)
		case "event":
			// 指标标签只用固定的 "event"，不用 e.Name：name 由调用方传入，
			// 放进标签等于把指标基数交给外部——随机名字几百次就能把
			// tenon_frontend_events_total 的标签打爆。
			// 具体事件名进日志明细，聚合看 type + page 已经够用。
			telemetry.ObserveFrontendEvent(e.Type, page)
			log.Info("前端事件",
				zap.String("name", truncate(e.Name, 64)),
				zap.String("page", page))
		}
	}
	c.Status(http.StatusNoContent)
}

// truncate 去掉首尾空白后按字符数截断，避免超长字段把日志与指标撑坏。
//
// 只保留这一层薄包装：按 rune 边界截断的实现只有 utils.TruncateRunes 一份，
// 之前这里另写了一份按字节回退的逻辑，两份迟早会在边界上不一致。
func truncate(s string, max int) string {
	return utils.TruncateRunes(strings.TrimSpace(s), max)
}
