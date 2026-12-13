package httpc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MITEZ360/tenon/pkg/telemetry"
)

const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"

// TestDoInjectsTrace 外部调用也必须带链路头。
//
// 这是本轮改造要解决的问题：短信、支付、OAuth 四处各自持 http.Client 时，
// 调第三方的那一刻 traceparent 就断了——日志里有链路，APM 里查不到这次调用。
func TestDoInjectsTrace(t *testing.T) {
	var gotTrace, gotTraceparent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTrace = r.Header.Get("X-Trace-Id")
		gotTraceparent = r.Header.Get("traceparent")
		_, _ = w.Write([]byte(`ok`))
	}))
	defer srv.Close()

	c := New("test.vendor", 0)
	ctx := telemetry.WithSpan(context.Background(), traceID, "b7ad6b7169203331", "00")
	if _, code, err := c.Do(ctx, http.MethodPost, srv.URL, nil, []byte(`{}`)); err != nil {
		t.Fatalf("请求失败: %v", err)
	} else if code != http.StatusOK {
		t.Fatalf("状态码应为 200，实际 %d", code)
	}

	if gotTrace != traceID {
		t.Fatalf("X-Trace-Id 应为 %s，实际 %q", traceID, gotTrace)
	}
	parts := strings.Split(gotTraceparent, "-")
	if len(parts) != 4 || parts[1] != traceID || parts[2] != "b7ad6b7169203331" || parts[3] != "00" {
		t.Fatalf("traceparent 应复用当前请求的 trace/span/flags，实际 %q", gotTraceparent)
	}
}

// TestDoReturnsBodyOn4xx 厂商的 4xx 常带可读错误码（签名不对、模板未审核），
// 调用方要按 body 判断，因此不能当传输错误抛出去。
func TestDoReturnsBodyOn4xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"Code":"InvalidSignature"}`))
	}))
	defer srv.Close()

	body, code, err := New("test.vendor", 0).Do(context.Background(), http.MethodGet, srv.URL, nil, nil)
	if err != nil {
		t.Fatalf("4xx 不应作为传输错误返回: %v", err)
	}
	if code != http.StatusBadRequest {
		t.Fatalf("状态码应为 400，实际 %d", code)
	}
	if !strings.Contains(string(body), "InvalidSignature") {
		t.Fatalf("响应体应原样返回，实际 %q", body)
	}
}

// TestDoNetworkError 连不上时返回 error，且 error.type 归类为低基数类别。
func TestDoNetworkError(t *testing.T) {
	// 关掉的 server 端口不会被复用，连接必然失败
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	c := New("test.vendor", 0)
	if _, code, err := c.Do(context.Background(), http.MethodGet, url, nil, nil); err == nil {
		t.Fatal("连接失败应返回 error")
	} else if code != 0 {
		t.Fatalf("没拿到响应时状态码应为 0，实际 %d", code)
	}
}

// TestClassifyIsLowCardinality error.type 必须是低基数：把 err.Error() 直接当标签
// 会把 URL、端口、超时秒数全塞进去，每个请求一个新值。
func TestClassifyIsLowCardinality(t *testing.T) {
	cases := map[string]string{
		"构造请求失败: bad url":                                                       "request_build_error",
		"读取响应失败: unexpected EOF":                                                "read_error",
		"请求 GET http://x 失败: dial tcp 127.0.0.1:9: connect: connection refused": "connection_error",
	}
	for msg, want := range cases {
		if got := classify(errText(msg)); got != want {
			t.Fatalf("%q 应归类为 %s，实际 %s", msg, want, got)
		}
	}
	if classify(nil) != "" {
		t.Fatal("nil error 不应有 error.type")
	}
}

type errText string

func (e errText) Error() string { return string(e) }
