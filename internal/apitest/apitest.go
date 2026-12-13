// Package apitest 提供接口层的测试装置：不监听端口、不连网络，
// 直接用 gin 的测试上下文调用处理器。
//
// 它是普通包而不是 _test.go，因为要被多个模块的测试共用；
// 只有测试会 import 它，因此不会进任何发行版二进制。
package apitest

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/platform/authn"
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
	return call(t, handler, nil, httptest.NewRequest(method, target, bytes.NewReader(payload(body))), params)
}

// CallAs 同 Call，但先注入登录主体。
//
// 处理器里靠 middleware.Identity(c) 取当前用户（数据范围、操作者 ID 都来自它），
// 不注入就恒为「未登录」，凡是带权限判断的接口都只能测到拒绝分支。
func CallAs(
	t *testing.T,
	handler gin.HandlerFunc,
	identity *authn.Identity,
	method, target, body string,
	params gin.Params,
) (*httptest.ResponseRecorder, Envelope) {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(payload(body)))
	w, env := call(t, handler, identity, req, params)
	return w, env
}

// CallWith 同 Call，但允许在发请求前改请求（带 Cookie、自定义头等）。
//
// 刷新令牌这类接口既接受请求体也接受 HttpOnly Cookie，两条通路都必须能测到；
// 没有这个入口就只能验一半。
func CallWith(
	t *testing.T,
	handler gin.HandlerFunc,
	identity *authn.Identity,
	method, target, body string,
	params gin.Params,
	tweak func(*http.Request),
) (*httptest.ResponseRecorder, Envelope) {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(payload(body)))
	if tweak != nil {
		tweak(req)
	}
	return call(t, handler, identity, req, params)
}

// CallFile 以 multipart 表单提交单个文件（导入类接口用）。
func CallFile(
	t *testing.T,
	handler gin.HandlerFunc,
	field, filename string,
	content []byte,
) (*httptest.ResponseRecorder, Envelope) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("构造上传表单失败: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("写入上传内容失败: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("关闭上传表单失败: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return call(t, handler, nil, req, nil)
}

func payload(body string) []byte {
	if body == "" {
		return nil
	}
	return []byte(body)
}

func call(
	t *testing.T,
	handler gin.HandlerFunc,
	identity *authn.Identity,
	req *http.Request,
	params gin.Params,
) (*httptest.ResponseRecorder, Envelope) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	// 只有 JSON 请求需要预设 Content-Type；multipart 的 boundary 由调用方带上。
	if req.Header.Get("Content-Type") == "" {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	c.Params = params
	if identity != nil {
		c.Set("identity", identity)
	}

	handler(c)
	// 只写状态码不写体（如 204）的处理器不会自动落到 recorder：gin 的
	// ResponseWriter 把 header 延迟到 WriteHeaderNow。真实服务里由引擎收尾，
	// 测试直接调 handler 时必须自己补这一下，否则永远读到默认的 200。
	c.Writer.WriteHeaderNow()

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
