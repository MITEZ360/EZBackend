// Package testkit 提供单元测试用的替身（mock/fake）。
//
// 为什么单独成包：多个模块的测试都要用同一套替身，放在各 _test.go 里会重复实现；
// 只有测试会 import 它，因此不会进任何发行版二进制。
//
// 三个替身各自解决的问题：
//   - Cache：可注入故障的缓存。用来验证「缓存整体不可用时业务是否仍能走数据库」，
//     这件事用真 Redis 测不了（不可能真把 Redis 停了），用进程内缓存也测不了（它不报错）。
//   - HTTP：可编排响应与网络错误的 HTTP 客户端。第三方登录、webhook 这类流程
//     不该连真实提供方，用它可以精确模拟「返回 200 但 errcode=40013」这种线上才见得到的形态。
//   - FailTable：让指定表上的某类数据库操作失败。用来覆盖「数据库报错」分支——
//     这些分支在正常测试里永远走不到，但恰恰是最容易写错的地方（比如把错误吞掉当成功）。
package testkit

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/platform/cache"
)

// ErrUnavailable 模拟缓存/网络不可用。
var ErrUnavailable = errors.New("testkit: 依赖不可用")

// ---------------------------------------------------------------- 缓存替身

type cacheEntry struct {
	val []byte
	exp time.Time
}

// Cache 实现 cache.Cache，行为与进程内缓存一致，额外提供故障注入与调用计数。
//
// 故障注入的价值在于反向验证：登录、鉴权这些链路在缓存挂掉时应当降级到数据库，
// 而不是把用户挡在门外。这类结论只有「缓存能主动报错」时才能测出来。
type Cache struct {
	mu    sync.Mutex
	data  map[string]cacheEntry
	block map[string]bool // 被禁用的操作：get/set/delete/incr/expire/ttl
	calls map[string]int
}

var _ cache.Cache = (*Cache)(nil)

// NewCache 创建内存缓存替身。
func NewCache() *Cache {
	return &Cache{data: map[string]cacheEntry{}, block: map[string]bool{}, calls: map[string]int{}}
}

// Block 让指定操作返回错误（get/set/delete/incr/expire/ttl），传 "all" 表示全部。
func (c *Cache) Block(ops ...string) *Cache {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, op := range ops {
		c.block[op] = true
		if op == "all" {
			c.block = map[string]bool{"get": true, "set": true, "delete": true,
				"incr": true, "expire": true, "ttl": true}
		}
	}
	return c
}

// Unblock 恢复全部操作。
func (c *Cache) Unblock() *Cache {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.block = map[string]bool{}
	return c
}

// Calls 返回某个操作被调用的次数，用于断言「确实没有去查缓存」这类行为。
func (c *Cache) Calls(op string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[op]
}

// Len 返回当前仍在有效期内的键数量。
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, e := range c.data {
		if e.exp.IsZero() || time.Now().Before(e.exp) {
			n++
		}
	}
	return n
}

// ExpireAll 立刻让所有键过期，模拟 TTL 到点。
func (c *Cache) ExpireAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.data {
		e.exp = time.Now().Add(-time.Second)
		c.data[k] = e
	}
}

func (c *Cache) blocked(op string) bool {
	return c.block[op] || c.block["all"]
}

func (c *Cache) Get(_ context.Context, key string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls["get"]++
	if c.blocked("get") {
		return nil, ErrUnavailable
	}
	e, ok := c.data[key]
	if !ok || (!e.exp.IsZero() && time.Now().After(e.exp)) {
		return nil, ErrUnavailable
	}
	return append([]byte(nil), e.val...), nil
}

func (c *Cache) Set(_ context.Context, key string, val []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls["set"]++
	if c.blocked("set") {
		return ErrUnavailable
	}
	e := cacheEntry{val: append([]byte(nil), val...)}
	if ttl > 0 {
		e.exp = time.Now().Add(ttl)
	}
	c.data[key] = e
	return nil
}

func (c *Cache) Delete(_ context.Context, keys ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls["delete"]++
	if c.blocked("delete") {
		return ErrUnavailable
	}
	for _, k := range keys {
		delete(c.data, k)
	}
	return nil
}

func (c *Cache) Exists(_ context.Context, key string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls["exists"]++
	if c.blocked("exists") {
		return false, ErrUnavailable
	}
	e, ok := c.data[key]
	return ok && (e.exp.IsZero() || time.Now().Before(e.exp)), nil
}

func (c *Cache) Incr(_ context.Context, key string, delta int64) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls["incr"]++
	if c.blocked("incr") {
		return 0, ErrUnavailable
	}
	var n int64
	if e, ok := c.data[key]; ok {
		n, _ = strconv.ParseInt(string(e.val), 10, 64)
		n += delta
		c.data[key] = cacheEntry{val: []byte(strconv.FormatInt(n, 10)), exp: e.exp}
		return n, nil
	}
	n = delta
	c.data[key] = cacheEntry{val: []byte(strconv.FormatInt(n, 10))}
	return n, nil
}

func (c *Cache) Expire(_ context.Context, key string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls["expire"]++
	if c.blocked("expire") {
		return ErrUnavailable
	}
	e, ok := c.data[key]
	if !ok {
		return ErrUnavailable
	}
	e.exp = time.Now().Add(ttl)
	c.data[key] = e
	return nil
}

func (c *Cache) TTL(_ context.Context, key string) (time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls["ttl"]++
	if c.blocked("ttl") {
		return 0, ErrUnavailable
	}
	e, ok := c.data[key]
	if !ok {
		return 0, ErrUnavailable
	}
	if e.exp.IsZero() {
		return -1, nil
	}
	return time.Until(e.exp), nil
}

func (c *Cache) Kind() string { return "mock" }

func (c *Cache) Close() error { return nil }

// ---------------------------------------------------------------- HTTP 替身

type route struct {
	method   string
	contains string
	status   int
	body     string
	fn       func(*http.Request) (*http.Response, error)
}

// Request 记录一次被拦截的请求，供断言「按约定发出了哪些请求」。
type Request struct {
	Method string
	URL    string
	Body   string
	Header http.Header
}

// HTTP 是可编排的 HTTP 客户端替身：按「方法 + URL 片段」匹配响应，
// 也可以直接给一个函数来模拟网络错误。
type HTTP struct {
	mu     sync.Mutex
	routes []route
	reqs   []Request
}

// NewHTTP 创建 HTTP 替身。
func NewHTTP() *HTTP { return &HTTP{} }

// On 约定某个请求返回固定状态码与响应体。method 传空串表示不限方法。
func (m *HTTP) On(method, urlContains string, status int, body string) *HTTP {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routes = append(m.routes, route{method: method, contains: urlContains, status: status, body: body})
	return m
}

// OnFunc 用函数决定响应，用于模拟网络错误、读取请求体后动态应答等。
func (m *HTTP) OnFunc(method, urlContains string, fn func(*http.Request) (*http.Response, error)) *HTTP {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routes = append(m.routes, route{method: method, contains: urlContains, fn: fn})
	return m
}

// Requests 返回已拦截的请求。
func (m *HTTP) Requests() []Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Request(nil), m.reqs...)
}

// Client 返回一个把请求交给本替身的 http.Client（不联网）。
func (m *HTTP) Client() *http.Client { return &http.Client{Transport: m} }

// RoundTrip 实现 http.RoundTripper。
func (m *HTTP) RoundTrip(req *http.Request) (*http.Response, error) {
	body := ""
	if req.Body != nil {
		b, _ := io.ReadAll(io.LimitReader(req.Body, 1<<20))
		_ = req.Body.Close()
		body = string(b)
	}

	m.mu.Lock()
	m.reqs = append(m.reqs, Request{Method: req.Method, URL: req.URL.String(), Body: body, Header: req.Header.Clone()})
	// 按「最具体优先」匹配：/user 与 /user/emails 都能命中后者时取后者，
	// 否则编排顺序会让更短的片段抢走请求，测试结果取决于注册顺序。
	var hit *route
	for i := range m.routes {
		r := &m.routes[i]
		if r.method != "" && r.method != req.Method {
			continue
		}
		if !strings.Contains(req.URL.String(), r.contains) {
			continue
		}
		if hit == nil || len(r.contains) > len(hit.contains) {
			hit = r
		}
	}
	m.mu.Unlock()

	if hit == nil {
		// 没编排到的请求要显式失败：静默返回 200 会让测试在「没发请求」时照样绿。
		return nil, errors.New("testkit: 未编排的请求 " + req.Method + " " + req.URL.String())
	}
	if hit.fn != nil {
		return hit.fn(req)
	}
	status := hit.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(hit.body)),
		Request:    req,
	}, nil
}

// ---------------------------------------------------------------- 数据库故障注入

var cbSeq int64

// FailTable 让指定表上的某类操作返回 err。
//
// op 取值：query / create / update / delete。表名可留空表示该类操作全部失败
// （用于验证「任何一步出错都不能当成功返回」）。
func FailTable(db *gorm.DB, op, table string, err error) {
	name := "testkit:fail_" + op + "_" + strconv.FormatInt(atomic.AddInt64(&cbSeq, 1), 10)
	fail := func(tx *gorm.DB) {
		if table == "" || tableOf(tx) == table {
			_ = tx.AddError(err)
		}
	}
	// 不引入中间变量：GORM 的回调处理器类型未导出，直接链式注册。
	switch op {
	case "query":
		if err := db.Callback().Query().Before("gorm:query").Register(name, fail); err != nil {
			panic("testkit: 注册故障注入回调失败: " + err.Error())
		}
	case "create":
		if err := db.Callback().Create().Before("gorm:create").Register(name, fail); err != nil {
			panic("testkit: 注册故障注入回调失败: " + err.Error())
		}
	case "update":
		if err := db.Callback().Update().Before("gorm:update").Register(name, fail); err != nil {
			panic("testkit: 注册故障注入回调失败: " + err.Error())
		}
	case "delete":
		if err := db.Callback().Delete().Before("gorm:delete").Register(name, fail); err != nil {
			panic("testkit: 注册故障注入回调失败: " + err.Error())
		}
	}
}

// tableOf 取当前语句的目标表；GORM 有时只在 Model 上带类型，要兜一层。
func tableOf(tx *gorm.DB) string {
	if tx.Statement == nil {
		return ""
	}
	if tx.Statement.Table != "" {
		return tx.Statement.Table
	}
	if tx.Statement.Model != nil {
		if named, ok := tx.Statement.Model.(interface{ TableName() string }); ok {
			return named.TableName()
		}
	}
	return ""
}
