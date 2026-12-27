package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/model"
)

// auditSink 收集推送进来的操作日志，供断言。
type auditSink struct{ entries []*model.OperationLog }

func (s *auditSink) Push(e *model.OperationLog) { s.entries = append(s.entries, e) }

// eventSink 收集审计事件。
type eventSink struct {
	topics []string
	data   []any
}

func (s *eventSink) Publish(_ context.Context, topic string, data any) {
	s.topics = append(s.topics, topic)
	s.data = append(s.data, data)
}

func auditEngine(sink *auditSink, pub Publisher) *gin.Engine {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(func(c *gin.Context) {
		c.Set("user_id", "u-1")
		c.Set("username", "bob")
		c.Next()
	}, Audit(sink, pub))
	e.POST("/api/v1/user", func(c *gin.Context) {
		AuditInfo(c, "用户管理", "新建用户")
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"id": 7}})
	})
	e.GET("/api/v1/user", func(c *gin.Context) { c.Status(http.StatusOK) })
	e.POST("/api/v1/auth/login", func(c *gin.Context) { c.Status(http.StatusOK) })
	e.POST("/api/v1/upload", func(c *gin.Context) {
		c.String(http.StatusOK, "done")
	})
	return e
}

// TestAuditSkipsReadsAndLogin 只记写操作，且登录/刷新不记：
// 登录请求体里有明文密码，记下来等于把密码存进审计表；刷新同理带令牌。
func TestAuditSkipsReadsAndLogin(t *testing.T) {
	sink := &auditSink{}
	e := auditEngine(sink, nil)

	do(e, httptest.NewRequest(http.MethodGet, "/api/v1/user", nil))
	if len(sink.entries) != 0 {
		t.Fatalf("GET 不应产生审计记录，实际 %d", len(sink.entries))
	}

	login := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"password":"x"}`))
	login.Header.Set("Content-Type", "application/json")
	do(e, login)
	if len(sink.entries) != 0 {
		t.Fatalf("登录路径不应产生审计记录，实际 %d", len(sink.entries))
	}
}

// TestAuditCapturesWrite 写操作要落一条完整记录：模块/动作/状态/耗时/请求摘要/响应摘要，
// 并发布 audit.operation 事件供指标订阅。
func TestAuditCapturesWrite(t *testing.T) {
	sink := &auditSink{}
	pub := &eventSink{}
	e := auditEngine(sink, pub)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user", strings.NewReader(`{"username":"bob"}`))
	req.Header.Set("Content-Type", "application/json")
	do(e, req)

	if len(sink.entries) != 1 {
		t.Fatalf("写操作应记一条审计，实际 %d", len(sink.entries))
	}
	got := sink.entries[0]
	if got.Module != "用户管理" || got.Action != "新建用户" {
		t.Fatalf("模块/动作应取 AuditInfo 的声明，实际 %s / %s", got.Module, got.Action)
	}
	if got.Status != http.StatusOK || got.Username != "bob" || got.UserID != "u-1" {
		t.Fatalf("记录字段不全: %+v", got)
	}
	// 响应体必须被捕获，否则审计只剩"改过"，看不出改成了什么
	if !strings.Contains(got.Response, `"id":7`) {
		t.Fatalf("响应摘要应被捕获，实际 %q", got.Response)
	}

	if len(pub.topics) != 1 || pub.topics[0] != "audit.operation" {
		t.Fatalf("应发布 audit.operation，实际 %v", pub.topics)
	}
}

// TestAuditMaskesSecrets 请求摘要里的敏感值必须被替换。
//
// 原来的实现只枚举了 password / token 等几个精确字段名，漏掉 apiKey、
// privateKey、accessKeySecret——支付配置与开放接口正是这些名字，
// 它们会被原样写进审计表。
func TestAuditMaskesSecrets(t *testing.T) {
	sink := &auditSink{}
	e := auditEngine(sink, nil)

	body := `{"username":"bob","password":"p@ssw0rd","apiKey":"ak_live_secret",` +
		`"privateKey":"-----BEGIN PRIVATE KEY-----","accessKeySecret":"sk_123",` +
		`"nickname":"bobby"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	do(e, req)

	if len(sink.entries) != 1 {
		t.Fatalf("应记一条审计，实际 %d", len(sink.entries))
	}
	req2 := sink.entries[0].Request
	for _, leak := range []string{"p@ssw0rd", "ak_live_secret", "BEGIN PRIVATE KEY", "sk_123"} {
		if strings.Contains(req2, leak) {
			t.Fatalf("审计摘要泄漏了敏感值 %q: %s", leak, req2)
		}
	}
	// 非敏感字段要保留，否则审计失去价值
	if !strings.Contains(req2, "bobby") {
		t.Fatalf("非敏感字段应保留，实际 %s", req2)
	}
}

// TestSanitizeTruncates 摘要超过 2KB 要截断：请求体上限是 32MB，
// 全量入库会让审计表膨胀几个数量级。
func TestSanitizeTruncates(t *testing.T) {
	out := sanitizeBody([]byte(strings.Repeat("a", 5000)))
	if len(out) > 2100 {
		t.Fatalf("摘要应截断到 2KB 附近，实际 %d", len(out))
	}
	if !strings.HasSuffix(out, "(截断)") {
		t.Fatalf("截断应带标记，实际结尾 %q", out[max(0, len(out)-10):])
	}
	if sanitizeBody(nil) != "" {
		t.Fatal("空请求体应返回空串")
	}
}

// TestAuditMultipartNotRead multipart 请求体不能被预读：
// Gin 的 FormFile 依赖完整未消费的 Body，预读会让文件上传失败。
func TestAuditMultipartNotRead(t *testing.T) {
	sink := &auditSink{}
	e := auditEngine(sink, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", strings.NewReader("file-content"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=xyz")
	do(e, req)

	if len(sink.entries) != 1 {
		t.Fatalf("应记一条审计，实际 %d", len(sink.entries))
	}
	if !strings.Contains(sink.entries[0].Request, "不记录") {
		t.Fatalf("multipart 请求体应标记为不记录，实际 %q", sink.entries[0].Request)
	}
}

// TestGuessModuleAndMethodName 未声明 AuditInfo 时按路径与方法兜底，
// 保证每条记录都有可读的模块与动作。
func TestGuessModuleAndMethodName(t *testing.T) {
	cases := map[string]string{
		"/api/v1/news/":    "news",
		"/api/v1/file":     "file",
		"/internal/health": "health",
	}
	for route, want := range cases {
		if got := guessModule(route); got != want {
			t.Fatalf("guessModule(%q) = %q，期望 %q", route, got, want)
		}
	}
	if methodName(http.MethodPost) != "create" || methodName(http.MethodPut) != "update" ||
		methodName(http.MethodDelete) != "delete" {
		t.Fatal("写方法应映射为 create/update/delete")
	}
}

// TestAuditSkipAudit 路由或 handler 声明跳过时不落库也不发事件，
// 但请求体仍完整交给 handler（审计的预读不能吃掉业务输入）。
func TestAuditSkipAudit(t *testing.T) {
	sink := &auditSink{}
	pub := &eventSink{}
	e := auditEngine(sink, pub)

	// 前置中间件里声明：连请求体都不预读。
	skipped := make(chan bool, 1)
	e.POST("/api/v1/skip-before", func(c *gin.Context) {
		SkipAudit(c)
		c.Next()
	}, func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		skipped <- len(body) > 0
		c.Status(http.StatusOK)
	})
	// handler 内声明：请求体已还原，不得影响业务读取。
	e.POST("/api/v1/skip-inside", func(c *gin.Context) {
		SkipAudit(c)
		body, _ := io.ReadAll(c.Request.Body)
		skipped <- len(body) > 0
		c.Status(http.StatusOK)
	})

	for _, path := range []string{"/api/v1/skip-before", "/api/v1/skip-inside"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"text":"long conversation"}`))
		req.Header.Set("Content-Type", "application/json")
		do(e, req)
		if !<-skipped {
			t.Fatalf("%s 的 handler 应读到完整请求体", path)
		}
	}
	if len(sink.entries) != 0 {
		t.Fatalf("SkipAudit 后不应落审计，实际 %d 条", len(sink.entries))
	}
	if len(pub.topics) != 0 {
		t.Fatalf("SkipAudit 后不应发布审计事件，实际 %v", pub.topics)
	}
}
