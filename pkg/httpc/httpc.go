// Package httpc 是出站 HTTP 调用的统一入口，用于访问外部第三方（短信、支付、
// OAuth 等）而不是内部服务。
//
// 与 pkg/client 的分工：
//   - pkg/client 面向内部服务：服务发现、负载均衡、熔断、统一响应体解析；
//   - httpc 面向外部厂商：单一地址、原始响应体、不做业务码解析（厂商格式各不相同）。
//
// 两者都必须做的事只有一件——链路注入与出站指标。之前四份手写 http.Client
// （短信两家、支付、OAuth）各自 new 一个 client，结果是：调用第三方时
// traceparent 断掉（链路到厂商门口就没了），也没有任何耗时指标。第三方慢
// 或者报错，只能靠业务日志猜。
package httpc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/MITEZ360/tenon/pkg/telemetry"
)

// maxBody 是响应的读取上限。第三方响应正常是几 KB，8MB 足够容纳任何
// 错误页或 HTML 报错；超过说明对方返回了非预期内容，截断比 OOM 好。
const maxBody = 8 << 20

// Client 是一个带超时、链路注入与指标的外部 HTTP 客户端。并发安全。
type Client struct {
	hc *http.Client
	// label 是 http_client_request_duration_seconds 的 server_address 标签值。
	// 语义约定要求这里填「客户端配置的地址」，用逻辑名（sms.tencent）比填
	// 完整 URL 好：后者带 query 会打爆标签基数，也可能泄漏密钥。
	label string
}

// New 创建客户端。timeout <= 0 时取 10 秒——外部厂商的正常响应都在秒级，
// 10 秒足够，再长只会让调用方陪着一起卡。
func New(label string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Client{hc: &http.Client{Timeout: timeout}, label: label}
}

// NewWithClient 用现成的 http.Client 构造。
//
// 存在的理由有两个：测试需要注入 httptest 的 Transport；调用方若已有共享的
// 连接池（比如同一个厂商的多个接口），复用它可以避免重复建连接池。
// 传入的 client 必须自带 Timeout，否则外部调用会无限等待。
func NewWithClient(label string, hc *http.Client) *Client {
	if hc == nil {
		return New(label, 0)
	}
	return &Client{hc: hc, label: label}
}

// Label 返回指标里使用的地址标签，便于调用方在日志里对齐。
func (c *Client) Label() string { return c.label }

// Do 发出一次请求，返回响应体与状态码。
//
// 非 2xx 不当作错误：厂商的 4xx 常常带可读的错误码（签名不对、模板未审核），
// 需要调用方按 body 判断；这里只在网络层失败时返回 error。
// errorType 为空表示成功拿到响应。
func (c *Client) Do(ctx context.Context, method, url string, header http.Header, body []byte) ([]byte, int, error) {
	start := time.Now()

	data, code, err := c.do(ctx, method, url, header, body)

	// 4xx/5xx 由 http_response_status_code 表达，error.type 不重复记状态码；
	// 语义约定里 error.type 是条件属性，只在真正的传输/解析失败时出现。
	errorType := ""
	if err != nil {
		errorType = classify(err)
	}

	telemetry.ObserveOutbound(c.label, method, code, errorType, time.Since(start))
	return data, code, err
}

func (c *Client) do(ctx context.Context, method, url string, header http.Header, body []byte) ([]byte, int, error) {
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, 0, fmt.Errorf("构造请求失败: %w", err)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	// 链路注入只有一份实现：内部调用与外部调用用同一套规则。
	telemetry.InjectTrace(ctx, req.Header)

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("请求 %s %s 失败: %w", method, url, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("读取响应失败: %w", err)
	}
	return data, resp.StatusCode, nil
}

// classify 把错误归到低基数类别。error.type 必须是低基数：直接写 err.Error()
// 会把 URL、端口、超时秒数都塞进标签，每条一个新值。
func classify(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case bytes.Contains([]byte(msg), []byte("构造请求")):
		return "request_build_error"
	case bytes.Contains([]byte(msg), []byte("读取响应")):
		return "read_error"
	default:
		return "connection_error"
	}
}
