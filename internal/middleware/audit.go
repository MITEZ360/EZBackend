package middleware

import (
	"bytes"
	"context"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/idgen"
	"github.com/MITEZ360/tenon/pkg/utils"
)

// Auditor 接收操作日志，由审计模块异步落库。
type Auditor interface {
	Push(entry *model.OperationLog)
}

// Publisher 是事件总线的最小接口（*event.Bus 直接满足）。
type Publisher interface {
	Publish(ctx context.Context, topic string, data any)
}

// OperationEvent 是写操作完成后对外发布的事件，供指标、通知、外部同步等订阅。
type OperationEvent struct {
	Module   string `json:"module"`
	Action   string `json:"action"`
	Username string `json:"username"`
	Path     string `json:"path"`
	Status   int    `json:"status"`
	CostMS   int64  `json:"costMs"`
	TraceID  string `json:"traceId"`
}

// Audit 记录写操作审计日志（含请求/响应摘要），异步写入不阻塞请求；
// 同时向事件总线发布 audit.operation 事件（pub 可为 nil）。
func Audit(a Auditor, pub Publisher) gin.HandlerFunc {
	if a == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		method := c.Request.Method
		if method == "GET" || method == "HEAD" || method == "OPTIONS" {
			c.Next()
			return
		}
		if strings.Contains(c.Request.URL.Path, "/auth/login") ||
			strings.Contains(c.Request.URL.Path, "/auth/refresh") {
			c.Next()
			return
		}
		// 路由/中间件明确声明跳过：连请求体都不预读，直接放行。
		if c.GetBool("audit_skip") {
			c.Next()
			return
		}

		var reqBody []byte
		// 文件上传的 multipart 体不能被预读：Gin 的 FormFile 依赖完整未消费的 Body，
		// 按 4KB 截断后重建会导致解析失败（boundary 结尾丢失）。
		if c.Request.Body != nil {
			if strings.HasPrefix(c.ContentType(), "multipart/") {
				reqBody = []byte("[multipart/form-data 内容不记录]")
			} else {
				// 审计只记录前 2KB（见 sanitizeBody），但必须把完整请求体还给 handler。
				// 此前按 4KB 截断会破坏更长的 JSON，导致接口确定性失败。
				reqBody, _ = io.ReadAll(io.LimitReader(c.Request.Body, 32<<20))
				c.Request.Body = io.NopCloser(bytes.NewReader(reqBody))
			}
		}

		capture := &bodyCapture{ResponseWriter: c.Writer, buf: bytes.NewBuffer(nil), limit: 4 << 10}
		c.Writer = capture
		start := time.Now()
		c.Next()
		c.Writer = capture.ResponseWriter
		// handler 内调用 SkipAudit 也可跳过落库与事件发布（请求体已恢复给 handler）。
		if c.GetBool("audit_skip") {
			return
		}

		entry := &model.OperationLog{
			ID:        idgen.Next(),
			UserID:    c.GetString("user_id"),
			Username:  c.GetString("username"),
			Module:    c.GetString("audit_module"),
			Action:    c.GetString("audit_action"),
			Method:    method,
			Path:      c.Request.URL.Path,
			IP:        utils.ClientIP(c, true),
			Request:   sanitizeBody(reqBody),
			Response:  sanitizeBody(capture.buf.Bytes()),
			Status:    c.Writer.Status(),
			CostMS:    time.Since(start).Milliseconds(),
			TraceID:   c.GetString("trace_id"),
			CreatedAt: time.Now(),
		}
		if entry.Module == "" {
			entry.Module = guessModule(c.FullPath())
		}
		if entry.Action == "" {
			entry.Action = methodName(method)
		}
		if len(c.Errors) > 0 {
			entry.Error = c.Errors.String()
		}
		a.Push(entry)
		if pub != nil {
			pub.Publish(c.Request.Context(), "audit.operation", OperationEvent{
				Module: entry.Module, Action: entry.Action, Username: entry.Username,
				Path: entry.Path, Status: entry.Status, CostMS: entry.CostMS, TraceID: entry.TraceID,
			})
		}
	}
}

// AuditInfo 由业务处理器声明本次操作的模块与动作，供审计日志使用。
func AuditInfo(c *gin.Context, module, action string) {
	c.Set("audit_module", module)
	c.Set("audit_action", action)
}

// SkipAudit 让当前请求跳过操作审计（不落库、不发 audit.operation 事件）。
//
// 适合 AI 对话、长文本写接口这类请求体大且不适合留档的写操作：
// 可以在进入 Audit 之前的中间件里调用（连请求体都不预读），也可以在
// handler 内调用（响应与审计捕获会被丢弃，请求体仍已还原给 handler）。
func SkipAudit(c *gin.Context) {
	c.Set("audit_skip", true)
}

type bodyCapture struct {
	gin.ResponseWriter
	buf   *bytes.Buffer
	limit int
}

func (w *bodyCapture) Write(b []byte) (int, error) {
	if w.buf.Len() < w.limit {
		remain := w.limit - w.buf.Len()
		if len(b) <= remain {
			w.buf.Write(b)
		} else {
			w.buf.Write(b[:remain])
		}
	}
	return w.ResponseWriter.Write(b)
}

// sensitiveRe 匹配含敏感词的键，而不是枚举精确字段名。
//
// 枚举的问题在实际数据上立刻暴露：原来的列表里没有 apiKey / privateKey /
// accessKeySecret，而支付配置与开放接口正用这些名字——它们会被原样写进
// 审计表。键名是开放的（每个模块自己起），只能按子串识别。
//
// 只处理字符串值：`"tokenExpire": 3600` 这类数字没有泄漏风险，硬改成 "***"
// 反而让审计记录失去意义。
var sensitiveRe = regexp.MustCompile(`(?i)"[^"]*(password|passwd|pwd|secret|token|api_?key|private_?key|access_?key|credential)[^"]*"\s*:\s*"[^"]*"`)

func sanitizeBody(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	s := sensitiveRe.ReplaceAllString(string(b), `"$1":"***"`)
	if len(s) > 2048 {
		return s[:2048] + "...(截断)"
	}
	return s
}

func guessModule(route string) string {
	parts := strings.Split(strings.Trim(route, "/"), "/")
	if len(parts) >= 3 {
		return parts[2]
	}
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return "system"
}

func methodName(m string) string {
	switch m {
	case "POST":
		return "create"
	case "PUT", "PATCH":
		return "update"
	case "DELETE":
		return "delete"
	}
	return strings.ToLower(m)
}
