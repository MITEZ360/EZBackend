package cache

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

type fakeKVEntry struct {
	val        []byte
	expiration int64 // 秒级 epoch，0 表示永不过期
}

type fakeKV struct {
	mu       sync.Mutex
	token    string
	entries  map[string]fakeKVEntry
	lastTTL  int64
	failBoom bool
}

func newFakeKV(t *testing.T, token string) (*fakeKV, *httptest.Server) {
	t.Helper()
	f := &fakeKV{token: token, entries: map[string]fakeKVEntry{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeKV) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeKV) writeCFError(w http.ResponseWriter, status int, msg string) {
	f.writeJSON(w, status, map[string]any{
		"success": false, "errors": []map[string]any{{"code": 1000, "message": msg}},
	})
}

func (f *fakeKV) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		f.writeCFError(w, http.StatusUnauthorized, "Authentication error")
		return
	}
	const prefix = "/accounts/acct/storage/kv/namespaces/ns"
	escaped := r.URL.EscapedPath()
	if !strings.HasPrefix(escaped, prefix) {
		f.writeCFError(w, http.StatusNotFound, "namespace not found")
		return
	}
	rest := strings.TrimPrefix(escaped, prefix)
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().Unix()
	switch {
	case rest == "/keys" && r.Method == http.MethodGet:
		f.listKeys(w, r, now)
	case rest == "/bulk/delete" && r.Method == http.MethodPost:
		var keys []string
		if err := json.NewDecoder(r.Body).Decode(&keys); err != nil {
			f.writeCFError(w, http.StatusBadRequest, "invalid body")
			return
		}
		for _, k := range keys {
			delete(f.entries, k)
		}
		f.writeJSON(w, http.StatusOK, map[string]any{
			"success": true,
			"result":  map[string]any{"successful_key_count": len(keys), "unsuccessful_keys": []string{}},
		})
	case strings.HasPrefix(rest, "/values/") && (r.Method == http.MethodGet || r.Method == http.MethodPut || r.Method == http.MethodDelete):
		rawKey := strings.TrimPrefix(rest, "/values/")
		key, err := url.PathUnescape(rawKey)
		if err != nil {
			f.writeCFError(w, http.StatusBadRequest, "invalid key")
			return
		}
		if f.failBoom && key == "tenon:boom" {
			f.writeCFError(w, http.StatusInternalServerError, "boom")
			return
		}
		switch r.Method {
		case http.MethodGet:
			e, ok := f.entries[key]
			if !ok || (e.expiration > 0 && e.expiration <= now) {
				delete(f.entries, key)
				f.writeCFError(w, http.StatusNotFound, "not found")
				return
			}
			if e.expiration > 0 {
				w.Header().Set("Expiration", strconv.FormatInt(e.expiration, 10))
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(e.val)
		case http.MethodPut:
			ttlSec := int64(0)
			if raw := r.URL.Query().Get("expiration_ttl"); raw != "" {
				n, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || n < 60 {
					f.writeCFError(w, http.StatusBadRequest, "expiration_ttl must be at least 60")
					return
				}
				ttlSec = n
				f.lastTTL = n
			}
			body, _ := io.ReadAll(r.Body)
			e := fakeKVEntry{val: body}
			if ttlSec > 0 {
				e.expiration = now + ttlSec
			}
			f.entries[key] = e
			f.writeJSON(w, http.StatusOK, map[string]any{"success": true, "result": map[string]any{}})
		case http.MethodDelete:
			delete(f.entries, key)
			f.writeJSON(w, http.StatusOK, map[string]any{"success": true, "result": map[string]any{}})
		}
	default:
		f.writeCFError(w, http.StatusNotFound, "not found")
	}
}

func (f *fakeKV) listKeys(w http.ResponseWriter, r *http.Request, now int64) {
	prefix := r.URL.Query().Get("prefix")
	limit := 1000
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	offset := 0
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		offset, _ = strconv.Atoi(raw)
	}
	names := make([]string, 0, len(f.entries))
	for k, e := range f.entries {
		if e.expiration > 0 && e.expiration <= now {
			continue
		}
		if strings.HasPrefix(k, prefix) {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	if offset > len(names) {
		offset = len(names)
	}
	end := offset + limit
	if end > len(names) {
		end = len(names)
	}
	items := make([]map[string]any, 0, end-offset)
	for _, name := range names[offset:end] {
		item := map[string]any{"name": name}
		if e := f.entries[name]; e.expiration > 0 {
			item["expiration"] = e.expiration
		}
		items = append(items, item)
	}
	info := map[string]any{"count": len(items)}
	if end < len(names) {
		info["cursor"] = strconv.Itoa(end)
	}
	f.writeJSON(w, http.StatusOK, map[string]any{"success": true, "result": items, "result_info": info})
}

func kvConfig(srv *httptest.Server, token string) *config.Config {
	cfg := &config.Config{}
	cfg.Cache.Type = "cloudflare_kv"
	cfg.Cache.KV = config.CloudflareKV{
		AccountID: "acct", NamespaceID: "ns", APIToken: token,
		APIBase: srv.URL, Prefix: "tenon", Timeout: 2 * time.Second,
	}
	return cfg
}

func TestCloudflareKVBasic(t *testing.T) {
	f, srv := newFakeKV(t, "test-token")
	c, err := NewForConfig(kvConfig(srv, "test-token"), zap.NewNop())
	if err != nil {
		t.Fatalf("创建 Cloudflare KV 缓存失败: %v", err)
	}
	defer c.Close()
	if c.Kind() != "cloudflare_kv" {
		t.Fatalf("Kind 应为 cloudflare_kv，实际 %s", c.Kind())
	}
	ctx := context.Background()

	if _, err := c.Get(ctx, "missing"); !errors.Is(err, ErrMiss) {
		t.Fatalf("不存在的键应返回 ErrMiss，实际: %v", err)
	}
	// 短 TTL 应被抬到 Cloudflare 的最小 60 秒。
	if err := c.Set(ctx, "k", []byte("v"), 15*time.Second); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if f.lastTTL != 60 {
		t.Fatalf("TTL 应抬升为 60 秒，实际 %d", f.lastTTL)
	}
	got, err := c.Get(ctx, "k")
	if err != nil || string(got) != "v" {
		t.Fatalf("读取异常: %q %v", got, err)
	}
	ok, err := c.Exists(ctx, "k")
	if err != nil || !ok {
		t.Fatalf("Exists 异常: %v %v", ok, err)
	}
	if ttl, err := c.TTL(ctx, "k"); err != nil || ttl <= 0 || ttl > 2*time.Minute {
		t.Fatalf("TTL 异常: %v %v", ttl, err)
	}
	if err := c.Expire(ctx, "k", 2*time.Minute); err != nil {
		t.Fatalf("Expire 失败: %v", err)
	}
	if ttl, err := c.TTL(ctx, "k"); err != nil || ttl <= time.Minute || ttl > 3*time.Minute {
		t.Fatalf("Expire 后 TTL 异常: %v %v", ttl, err)
	}
	if err := c.Delete(ctx, "k"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if ok, _ := c.Exists(ctx, "k"); ok {
		t.Fatal("删除后仍存在")
	}
	if _, err := c.TTL(ctx, "missing"); !errors.Is(err, ErrMiss) {
		t.Fatalf("不存在的键 TTL 应返回 ErrMiss，实际: %v", err)
	}
}

func TestCloudflareKVIncrAndFailure(t *testing.T) {
	f, srv := newFakeKV(t, "test-token")
	c, err := NewForConfig(kvConfig(srv, "test-token"), zap.NewNop())
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	defer c.Close()
	ctx := context.Background()

	v, err := c.Incr(ctx, "counter", 1)
	if err != nil || v != 1 {
		t.Fatalf("首次自增异常: %d %v", v, err)
	}
	v, err = c.Incr(ctx, "counter", 2)
	if err != nil || v != 3 {
		t.Fatalf("第二次自增异常: %d %v", v, err)
	}
	// 带过期时间的计数自增后应保留过期时间。
	if err := c.Set(ctx, "timed", []byte("1"), 5*time.Minute); err != nil {
		t.Fatalf("写入 timed 失败: %v", err)
	}
	if v, err := c.Incr(ctx, "timed", 1); err != nil || v != 2 {
		t.Fatalf("自增 timed 异常: %d %v", v, err)
	}
	if ttl, err := c.TTL(ctx, "timed"); err != nil || ttl <= 0 {
		t.Fatalf("timed 应保留过期时间: %v %v", ttl, err)
	}

	// 服务端错误向上返回。
	f.failBoom = true
	if _, err := c.Get(ctx, "boom"); err == nil {
		t.Fatal("服务端 500 应返回错误")
	}
	if err := c.Set(ctx, "boom", []byte("x"), 0); err == nil {
		t.Fatal("写入 500 应返回错误")
	}
}

func TestCloudflareKVAdmin(t *testing.T) {
	_, srv := newFakeKV(t, "test-token")
	c, err := NewForConfig(kvConfig(srv, "test-token"), zap.NewNop())
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	defer c.Close()
	ctx := context.Background()
	for _, k := range []string{"sess:1", "sess:2", "other:1"} {
		if err := c.Set(ctx, k, []byte("x"), time.Minute); err != nil {
			t.Fatalf("写入 %s 失败: %v", k, err)
		}
	}
	be, err := BackendInfo(ctx, c)
	if err != nil || be.Kind != "cloudflare_kv" || be.Prefix != "tenon" {
		t.Fatalf("BackendInfo 异常: %+v %v", be, err)
	}
	keys, truncated, err := Scan(ctx, c, "sess", "", 100)
	if err != nil || truncated {
		t.Fatalf("Scan 异常: %v truncated=%v", err, truncated)
	}
	if len(keys) != 2 || keys[0].Key != "sess:1" || keys[1].Key != "sess:2" || keys[0].Namespace != "sess" {
		t.Fatalf("Scan 结果错误: %+v", keys)
	}
	n, err := DeleteKeys(ctx, c, []string{"sess:1", "sess:2"})
	if err != nil || n != 2 {
		t.Fatalf("DeleteKeys 异常: %d %v", n, err)
	}
	// 精确前缀只返回目标键。
	if keys, _, err := Scan(ctx, c, "other", "", 100); err != nil || len(keys) != 1 {
		t.Fatalf("前缀扫描错误: %+v %v", keys, err)
	}
	n, err = FlushNamespace(ctx, c, "other")
	if err != nil || n != 1 {
		t.Fatalf("FlushNamespace 异常: %d %v", n, err)
	}
}

func TestCloudflareKVConfigErrors(t *testing.T) {
	// 缺少必填项。
	bad := &config.Config{}
	bad.Cache.Type = "cloudflare_kv"
	if _, err := NewForConfig(bad, zap.NewNop()); err == nil {
		t.Fatal("缺少 Cloudflare KV 配置应报错")
	}
	// 鉴权失败：启动探测报错。
	_, srv := newFakeKV(t, "real-token")
	if _, err := NewForConfig(kvConfig(srv, "wrong-token"), zap.NewNop()); err == nil || !strings.Contains(err.Error(), "连接 Cloudflare KV 失败") {
		t.Fatalf("错误令牌应报错，实际: %v", err)
	}
	// optional 时降级为本地缓存。
	cfg := kvConfig(srv, "wrong-token")
	cfg.Cache.KV.Optional = true
	c, err := NewForConfig(cfg, zap.NewNop())
	if err != nil || c.Kind() != "local" {
		t.Fatalf("optional 失败应降级本地缓存: %v kind=%v", err, c)
	}
	_ = c.Close()
	// auto 下 Redis 与 KV 同时配置必须报错，避免静默选错。
	auto := &config.Config{}
	auto.Redis.Addr = "127.0.0.1:6379"
	auto.Cache.KV = config.CloudflareKV{AccountID: "a", NamespaceID: "n", APIToken: "t"}
	if _, err := NewForConfig(auto, zap.NewNop()); err == nil {
		t.Fatal("同时配置 Redis 与 KV 应报错")
	}
	// 不完整配置。
	partial := &config.Config{}
	partial.Cache.KV.AccountID = "only-account"
	if _, err := NewForConfig(partial, zap.NewNop()); err == nil {
		t.Fatal("不完整的 cache.kv 配置应报错")
	}
	// 未知类型。
	unknown := &config.Config{}
	unknown.Cache.Type = "memcached"
	if _, err := NewForConfig(unknown, zap.NewNop()); err == nil {
		t.Fatal("未知缓存类型应报错")
	}
}
