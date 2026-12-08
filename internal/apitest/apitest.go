// Package apitest 提供接口层的测试装置：不监听端口、不连网络，
// 直接用 gin 的测试上下文调用处理器。
//
// 它是普通包而不是 _test.go，因为要被多个模块的测试共用；
// 只有测试会 import 它，因此不会进任何发行版二进制。
package apitest

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

// Envelope 是后端统一响应体的测试视图。
type Envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// Call 构造一次请求并返回响应记录器与解析后的响应体。
//
//	params 用于 :id 这类路径参数；body 为空表示无请求体。
func Call(
	t *testing.T,
	handler gin.HandlerFunc,
	method, target, body string,
	params gin.Params,
) (*httptest.ResponseRecorder, Envelope) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	var reader *bytes.Reader
	if body == "" {
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader([]byte(body))
	}
	c.Request = httptest.NewRequest(method, target, reader)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params

	handler(c)

	var env Envelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w, env
}

// Path 构造单个 :id 路径参数。
func Path(id string) gin.Params { return gin.Params{{Key: "id", Value: id}} }

// Decode 把响应体里的 data 解到 out，失败即测试失败。
func Decode(t *testing.T, env Envelope, out any) {
	t.Helper()
	if len(env.Data) == 0 {
		t.Fatalf("响应没有 data 字段: %+v", env)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		t.Fatalf("解析 data 失败: %v（原文 %s）", err, string(env.Data))
	}
}

// Expect 断言 HTTP 状态与业务成功。
func Expect(t *testing.T, w *httptest.ResponseRecorder, env Envelope, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("期望 HTTP %d，实际 %d：%s", status, w.Code, w.Body.String())
	}
}
