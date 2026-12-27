package cache

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// ---- Cloudflare Workers KV 实现 ----
//
// KV 是最终一致且没有原子自增 / 条件写 / 原子锁的键值存储：
//   - Incr 采用读-改-写，仅适合单写者或弱一致计数（登录失败计数这类强一致
//     场景在多实例下会有并发偏差，要求严格请使用 Redis）；
//   - 分布式锁与分布式限流仍回落进程内实现（NewLimiter / Lock 只识别 Redis）；
//   - TTL 最小粒度为 60 秒，更短的 TTL 会按 60 秒写入；
//   - 同一 key 每秒最多写入一次，写入过快时 Cloudflare 返回 429，调用方需降频。

const (
	defaultCloudflareAPIBase = "https://api.cloudflare.com/client/v4"
	kvMinExpirationSeconds   = 60
	kvMaxValueBytes          = 25 << 20
	kvMaxKeyBytes            = 512
	kvBulkDeleteLimit        = 10000
)

type kvCache struct {
	cli         *http.Client
	baseURL     string
	accountID   string
	namespaceID string
	token       string
	prefix      string
}

func newCloudflareKV(cfg config.CloudflareKV, log *zap.Logger) (*kvCache, error) {
	account := strings.TrimSpace(cfg.AccountID)
	ns := strings.TrimSpace(cfg.NamespaceID)
	token := strings.TrimSpace(cfg.APIToken)
	if account == "" || ns == "" || token == "" {
		return nil, fmt.Errorf("Cloudflare KV 配置不完整：需要 account_id、namespace_id 与 api_token")
	}
	base := strings.TrimSuffix(strings.TrimSpace(cfg.APIBase), "/")
	if base == "" {
		base = defaultCloudflareAPIBase
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	k := &kvCache{
		cli:         &http.Client{Timeout: timeout},
		baseURL:     base,
		accountID:   account,
		namespaceID: ns,
		token:       token,
		prefix:      cfg.Prefix,
	}
	// 启动探测：验证凭据与网络可达。用只读的 list keys，成本低且不写入数据。
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := k.ping(ctx); err != nil {
		return nil, err
	}
	log.Info("缓存已启用 Cloudflare KV",
		zap.String("account_id", account), zap.String("namespace_id", ns),
		zap.String("prefix", cfg.Prefix), zap.String("api_base", base))
	return k, nil
}

func (k *kvCache) Kind() string { return "cloudflare_kv" }

func (k *kvCache) Close() error {
	k.cli.CloseIdleConnections()
	return nil
}

// key 拼接应用前缀。KV 的 key 上限 512 字节，超长由调用处直接拒绝。
func (k *kvCache) key(key string) string {
	if k.prefix == "" {
		return key
	}
	return k.prefix + ":" + key
}

func (k *kvCache) logicalKey(full string) string {
	if k.prefix == "" {
		return full
	}
	return strings.TrimPrefix(full, k.prefix+":")
}

func (k *kvCache) namespaceURL(suffix string) string {
	return k.baseURL + "/accounts/" + url.PathEscape(k.accountID) +
		"/storage/kv/namespaces/" + url.PathEscape(k.namespaceID) + suffix
}

func (k *kvCache) valueURL(fullKey string) string {
	return k.namespaceURL("/values/" + escapeKVKey(fullKey))
}

// escapeKVKey 按 URI 路径段编码 key。Cloudflare 文档要求对 :、!、% 等字符百分号编码；
// Go 的 PathEscape 会保留部分 pchar（如冒号），这里额外编码冒号以获得一致行为。
func escapeKVKey(key string) string {
	return strings.ReplaceAll(url.PathEscape(key), ":", "%3A")
}

func (k *kvCache) do(ctx context.Context, method, rawURL string, body []byte, contentType string) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+k.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return k.cli.Do(req)
}

type kvErrorItem struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type kvEnvelope struct {
	Success bool            `json:"success"`
	Errors  []kvErrorItem   `json:"errors"`
	Result  json.RawMessage `json:"result"`
}

func kvErrors(items []kvErrorItem) string {
	parts := make([]string, 0, len(items))
	for _, e := range items {
		parts = append(parts, fmt.Sprintf("[%d] %s", e.Code, e.Message))
	}
	if len(parts) == 0 {
		return "success=false"
	}
	return strings.Join(parts, "; ")
}

// cfErrorText 从错误响应提取可读信息，优先解析 Cloudflare errors 数组。
func cfErrorText(status int, raw []byte) string {
	msg := strings.TrimSpace(string(raw))
	var env kvEnvelope
	if json.Unmarshal(raw, &env) == nil && len(env.Errors) > 0 {
		msg = kvErrors(env.Errors)
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return fmt.Sprintf("HTTP %d: %s", status, msg)
}

// callJSON 发起请求并校验 Cloudflare JSON envelope，返回 result 字段。
func (k *kvCache) callJSON(ctx context.Context, method, rawURL string, body []byte, contentType, op string) (json.RawMessage, error) {
	resp, err := k.do(ctx, method, rawURL, body, contentType)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Cloudflare KV %s 失败（%s）", op, cfErrorText(resp.StatusCode, raw))
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var env kvEnvelope
	if json.Unmarshal(raw, &env) != nil {
		return nil, fmt.Errorf("Cloudflare KV %s 响应不是合法 JSON", op)
	}
	if !env.Success {
		return nil, fmt.Errorf("Cloudflare KV %s 失败: %s", op, kvErrors(env.Errors))
	}
	return env.Result, nil
}

func (k *kvCache) ping(ctx context.Context) error {
	_, err := k.callJSON(ctx, http.MethodGet, k.namespaceURL("/keys?limit=10"), nil, "", "连接检测")
	if err != nil {
		return fmt.Errorf("连接 Cloudflare KV 失败: %w", err)
	}
	return nil
}

func (k *kvCache) Get(ctx context.Context, key string) ([]byte, error) {
	b, _, err := k.getWithExpiration(ctx, key)
	return b, err
}

func (k *kvCache) getWithExpiration(ctx context.Context, key string) ([]byte, time.Time, error) {
	full := k.key(key)
	if len(full) > kvMaxKeyBytes {
		return nil, time.Time{}, fmt.Errorf("Cloudflare KV key 超过 %d 字节", kvMaxKeyBytes)
	}
	resp, err := k.do(ctx, http.MethodGet, k.valueURL(full), nil, "")
	if err != nil {
		return nil, time.Time{}, err
	}
	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return nil, time.Time{}, ErrMiss
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		_ = resp.Body.Close()
		return nil, time.Time{}, fmt.Errorf("Cloudflare KV 读取失败（%s）", cfErrorText(resp.StatusCode, raw))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, kvMaxValueBytes+1))
	_ = resp.Body.Close()
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(body) > kvMaxValueBytes {
		return nil, time.Time{}, fmt.Errorf("Cloudflare KV 值超过 %d 字节上限", kvMaxValueBytes)
	}
	var exp time.Time
	if raw := strings.TrimSpace(resp.Header.Get("Expiration")); raw != "" {
		if sec, err := strconv.ParseInt(raw, 10, 64); err == nil && sec > 0 {
			exp = time.Unix(sec, 0)
		} else if t, err := http.ParseTime(raw); err == nil {
			exp = t
		}
	}
	return body, exp, nil
}

func (k *kvCache) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	full := k.key(key)
	if len(full) > kvMaxKeyBytes {
		return fmt.Errorf("Cloudflare KV key 超过 %d 字节", kvMaxKeyBytes)
	}
	if len(val) > kvMaxValueBytes {
		return fmt.Errorf("Cloudflare KV 值超过 %d 字节上限", kvMaxValueBytes)
	}
	u := k.valueURL(full)
	if ttl > 0 {
		sec := int64((ttl + time.Second - 1) / time.Second)
		if sec < kvMinExpirationSeconds {
			sec = kvMinExpirationSeconds
		}
		u += "?expiration_ttl=" + strconv.FormatInt(sec, 10)
	}
	resp, err := k.do(ctx, http.MethodPut, u, val, "application/octet-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Cloudflare KV 写入失败（%s）", cfErrorText(resp.StatusCode, raw))
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		var env kvEnvelope
		if json.Unmarshal(raw, &env) == nil && !env.Success {
			return fmt.Errorf("Cloudflare KV 写入失败: %s", kvErrors(env.Errors))
		}
	}
	return nil
}

func (k *kvCache) Delete(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	full := make([]string, 0, len(keys))
	for _, key := range keys {
		if f := k.key(key); f != "" {
			full = append(full, f)
		}
	}
	if len(full) == 0 {
		return nil
	}
	_, err := k.deleteFull(ctx, full)
	return err
}

type kvBulkResult struct {
	SuccessfulKeyCount int      `json:"successful_key_count"`
	UnsuccessfulKeys   []string `json:"unsuccessful_keys"`
}

// deleteFull 调用批量删除接口，返回成功删除的数量。
func (k *kvCache) deleteFull(ctx context.Context, fullKeys []string) (int64, error) {
	var total int64
	for start := 0; start < len(fullKeys); start += kvBulkDeleteLimit {
		end := start + kvBulkDeleteLimit
		if end > len(fullKeys) {
			end = len(fullKeys)
		}
		chunk := fullKeys[start:end]
		payload, err := json.Marshal(chunk)
		if err != nil {
			return total, err
		}
		res, err := k.callJSON(ctx, http.MethodPost, k.namespaceURL("/bulk/delete"), payload, "application/json", "批量删除")
		if err != nil {
			return total, err
		}
		var br kvBulkResult
		if len(bytes.TrimSpace(res)) > 0 {
			_ = json.Unmarshal(res, &br)
		}
		if len(br.UnsuccessfulKeys) > 0 {
			return total + int64(br.SuccessfulKeyCount), fmt.Errorf("Cloudflare KV 批量删除有 %d 个键失败", len(br.UnsuccessfulKeys))
		}
		if br.SuccessfulKeyCount > 0 {
			total += int64(br.SuccessfulKeyCount)
		} else {
			total += int64(len(chunk))
		}
	}
	return total, nil
}

func (k *kvCache) Exists(ctx context.Context, key string) (bool, error) {
	_, err := k.Get(ctx, key)
	if errors.Is(err, ErrMiss) {
		return false, nil
	}
	return err == nil, err
}

func (k *kvCache) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	raw, exp, err := k.getWithExpiration(ctx, key)
	if err != nil && !errors.Is(err, ErrMiss) {
		return 0, err
	}
	var n int64
	ttl := time.Duration(0)
	now := time.Now()
	if err == nil {
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &n); err != nil {
				return 0, fmt.Errorf("cache: key %s 的值不是整数，无法自增: %w", key, err)
			}
		}
		if !exp.IsZero() {
			if !exp.After(now) {
				// 已到期但读取命中（缓存层延迟）：按不存在重新开始计数。
				n = 0
			} else {
				ttl = exp.Sub(now)
			}
		}
	}
	n += delta
	buf, _ := json.Marshal(n)
	if err := k.Set(ctx, key, buf, ttl); err != nil {
		return 0, err
	}
	return n, nil
}

func (k *kvCache) Expire(ctx context.Context, key string, ttl time.Duration) error {
	if ttl <= 0 {
		return nil
	}
	raw, _, err := k.getWithExpiration(ctx, key)
	if errors.Is(err, ErrMiss) {
		return nil
	}
	if err != nil {
		return err
	}
	return k.Set(ctx, key, raw, ttl)
}

type kvKeyItem struct {
	Name       string `json:"name"`
	Expiration int64  `json:"expiration"`
}

type kvListEnvelope struct {
	Success    bool          `json:"success"`
	Errors     []kvErrorItem `json:"errors"`
	Result     []kvKeyItem   `json:"result"`
	ResultInfo struct {
		Count  int    `json:"count"`
		Cursor string `json:"cursor"`
	} `json:"result_info"`
}

func (k *kvCache) listKeys(ctx context.Context, prefix, cursor string, limit int) ([]kvKeyItem, string, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	if prefix != "" {
		q.Set("prefix", prefix)
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	resp, err := k.do(ctx, http.MethodGet, k.namespaceURL("/keys?"+q.Encode()), nil, "")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("Cloudflare KV 列出键失败（%s）", cfErrorText(resp.StatusCode, raw))
	}
	var env kvListEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, "", fmt.Errorf("解析 Cloudflare KV 列表响应失败: %w", err)
	}
	if !env.Success {
		return nil, "", fmt.Errorf("Cloudflare KV 列出键失败: %s", kvErrors(env.Errors))
	}
	return env.Result, env.ResultInfo.Cursor, nil
}

func (k *kvCache) TTL(ctx context.Context, key string) (time.Duration, error) {
	full := k.key(key)
	if len(full) > kvMaxKeyBytes {
		return 0, fmt.Errorf("Cloudflare KV key 超过 %d 字节", kvMaxKeyBytes)
	}
	// KV 没有单键元数据查询接口，用精确前缀列出后找同名项。
	items, cursor, err := k.listKeys(ctx, full, "", 100)
	if err != nil {
		return 0, err
	}
	for {
		for _, it := range items {
			if it.Name != full {
				continue
			}
			if it.Expiration <= 0 {
				return -1, nil
			}
			left := time.Until(time.Unix(it.Expiration, 0))
			if left <= 0 {
				return 0, ErrMiss
			}
			return left, nil
		}
		if cursor == "" {
			return 0, ErrMiss
		}
		items, cursor, err = k.listKeys(ctx, full, cursor, 100)
		if err != nil {
			return 0, err
		}
	}
}

// scanKeys 适配运维中心缓存管理。Cloudflare list 只支持前缀过滤，
// 因此先按通配符前的前缀取列表，再用 path.Match 做本地过滤。
func (k *kvCache) scanKeys(ctx context.Context, pattern string, limit int) ([]KeyInfo, bool, error) {
	if limit <= 0 {
		limit = DefaultScanLimit
	}
	prefixPart := pattern
	if i := strings.IndexAny(pattern, "*?["); i >= 0 {
		prefixPart = pattern[:i]
	}
	fullPrefix := k.key(prefixPart)
	out := make([]KeyInfo, 0, min(limit, 128))
	truncated := false
	now := time.Now()
	cursor := ""
	for {
		items, next, err := k.listKeys(ctx, fullPrefix, cursor, 1000)
		if err != nil {
			return nil, false, err
		}
		for _, it := range items {
			logical := k.logicalKey(it.Name)
			if ok, err := path.Match(pattern, logical); err != nil || !ok {
				continue
			}
			ttl := int64(-1)
			if it.Expiration > 0 {
				left := int64(it.Expiration - now.Unix())
				if left <= 0 {
					continue
				}
				ttl = left
			}
			out = append(out, KeyInfo{
				Key: logical, Namespace: namespaceOf(logical),
				Type: "string", Size: 0, TTL: ttl,
			})
			if len(out) >= limit {
				truncated = true
				break
			}
		}
		if truncated {
			break
		}
		cursor = next
		if cursor == "" {
			break
		}
	}
	sortKeyInfos(out)
	return out, truncated, nil
}
