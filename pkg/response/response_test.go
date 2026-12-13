package response

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
)

func TestOKTranslatesDataMessage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(i18n.Middleware("zh-CN"))
	e.GET("/", func(c *gin.Context) {
		OK(c, gin.H{"message": "已保存", "id": "1"})
	})

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Locale", "en")
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)

	var body struct {
		Message string `json:"message"`
		Data    struct {
			Message string `json:"message"`
			ID      string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应解析失败: %v (%s)", err, w.Body.String())
	}
	if body.Message != "Success" {
		t.Errorf("顶层文案未翻译: %q", body.Message)
	}
	if body.Data.Message != "Saved" {
		t.Errorf("data.message 未翻译: %q", body.Data.Message)
	}
	if body.Data.ID != "1" {
		t.Errorf("其他数据字段被改动: %q", body.Data.ID)
	}
}

func TestOKKeepsDataMessageInChinese(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(i18n.Middleware("zh-CN"))
	e.GET("/", func(c *gin.Context) { OK(c, gin.H{"message": "已保存"}) })

	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := w.Body.String(); !contains(got, `"message":"已保存"`) {
		t.Errorf("中文模式应保持原文: %s", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TestFailEmitsProblemDetails 错误响应要能被按 RFC 7807 解析的客户端读懂：
// Content-Type 为 application/problem+json，且带 type/title/status/instance。
// 同时保留自有 code/message，既有前端不受影响。
func TestFailEmitsProblemDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.GET("/api/v1/demo", func(c *gin.Context) {
		Fail(c, errs.BadRequest("参数不对"))
	})

	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/demo", nil))

	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		t.Fatalf("Content-Type 应为 application/problem+json，实际 %q", ct)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON: %s", w.Body.String())
	}
	if body["status"] != float64(http.StatusBadRequest) {
		t.Fatalf("problem.status 应为 400，实际 %v", body["status"])
	}
	if body["type"] == "" || body["title"] == "" || body["instance"] != "/api/v1/demo" {
		t.Fatalf("problem 字段不全: %v", body)
	}
	if body["code"] == nil || body["message"] == nil {
		t.Fatalf("应保留自有 code/message: %v", body)
	}
}

// TestSuccessKeepsPlainJSON 成功响应不应带 problem 字段，也不改 Content-Type。
func TestSuccessKeepsPlainJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.GET("/ok", func(c *gin.Context) { OK(c, gin.H{"x": 1}) })

	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("成功响应仍应是 application/json，实际 %q", ct)
	}
	if strings.Contains(w.Body.String(), `"type"`) {
		t.Fatalf("成功响应不应带 problem 字段: %s", w.Body.String())
	}
}
