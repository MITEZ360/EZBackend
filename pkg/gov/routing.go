package gov

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// CompiledRoutes 是路由规则的执行视图。
//
// 控制面负责编译（规范化、排序、冲突校验），数据面只做执行。这样网关
// 不必在请求路径上解析 JSON、比较优先级，匹配成本只与路径段数有关。
type CompiledRoutes struct {
	byPrefix map[string][]*Route
}

// SortRoutes 规范化并排序规则，返回可直接下发的副本。
//
// 控制面用它给编译预览排序，数据面用 Compile 装配，两边共用同一套规则，
// 预览里看到的顺序就是请求真正命中的顺序。ID 为空的规则允许存在（预览阶段
// 还没有落库主键），由 Compile 在下发前过滤。
func SortRoutes(routes []Route) []Route {
	items := make([]Route, 0, len(routes))
	seen := make(map[string]bool, len(routes))
	for _, r := range routes {
		r.Prefix = normPrefix(r.Prefix)
		if r.Prefix == "" {
			continue
		}
		// 数据面收到的快照应已规范化；这里再兜底一次，保证手写/测试数据
		// 里的大小写与空白不会让 Host 条件静默失效。
		r.Host = strings.TrimSpace(strings.ToLower(r.Host))
		if r.ID != "" {
			if seen[r.ID] {
				continue
			}
			seen[r.ID] = true
		}
		if r.Weight <= 0 {
			r.Weight = 100
		}
		// 分流表是权威：只要它有内容，单值 Version 就失去意义，
		// 两者同时存在时数据面必须有一个确定的行为，不能各读各的。
		if s := NormalizeSplits(r.Splits); len(s) > 0 {
			r.Splits = s
			r.Version = ""
		} else {
			r.Splits = nil
		}
		items = append(items, r)
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := &items[i], &items[j]
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if ca, cb := specificity(a), specificity(b); ca != cb {
			return ca > cb
		}
		if len(a.Prefix) != len(b.Prefix) {
			return len(a.Prefix) > len(b.Prefix)
		}
		return a.ID < b.ID
	})
	return items
}

// Compile 编译规则集合。
//
// 排序必须完全确定，否则同一请求可能因注册顺序不同命中不同规则：
// 优先级降序 → 条件具体度降序 → 前缀长度降序 → ID 字典序。
func Compile(routes []Route) *CompiledRoutes {
	sorted := SortRoutes(routes)
	byPrefix := make(map[string][]*Route, len(sorted))
	for i := range sorted {
		// 数据面必须能按 ID 做失败摘除与灰度定位，没有 ID 的规则不参与转发。
		if sorted[i].ID == "" {
			continue
		}
		byPrefix[sorted[i].Prefix] = append(byPrefix[sorted[i].Prefix], &sorted[i])
	}
	return &CompiledRoutes{byPrefix: byPrefix}
}

// Match 返回第一条命中的规则；没有命中返回 nil。
//
// 前缀从最具体到最泛逐级尝试，命中前缀后再按编译顺序检查 Host/方法/Header/Query。
// 这保证 /api/v1/order/detail 优先于 /api/v1/order，而不会因为条件多就乱序。
// host 传请求的 Host（可带端口，会自动去掉端口并忽略大小写）。
func (c *CompiledRoutes) Match(method, host, path string, header http.Header, query url.Values) *Route {
	if c == nil {
		return nil
	}
	for _, prefix := range candidatePrefixes(path) {
		list := c.byPrefix[prefix]
		for _, r := range list {
			if r.match(method, host, header, query) {
				return r
			}
		}
	}
	return nil
}

// Len 返回规则总数，用于启动日志与监控。
func (c *CompiledRoutes) Len() int {
	if c == nil {
		return 0
	}
	n := 0
	for _, list := range c.byPrefix {
		n += len(list)
	}
	return n
}

func (r *Route) match(method, host string, header http.Header, query url.Values) bool {
	if !MatchHost(r.Host, host) {
		return false
	}
	if len(r.Methods) > 0 {
		ok := false
		for _, m := range r.Methods {
			if strings.EqualFold(m, method) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for k, want := range r.Headers {
		if header.Get(k) != want {
			return false
		}
	}
	for k, want := range r.Query {
		if query.Get(k) != want {
			return false
		}
	}
	return true
}

// NormalizeSplits 规范化分流表：去空白、丢弃非法项、按版本合并重复项。
//
// 不把权重换算成百分比。1:99 与 10:990 的比例相同，换算成整数百分比会把
// 1% 的灰度变成 1:99 再四舍五入，多轮放量后误差会累积到肉眼可见。
//
// 权重为 0 的项**保留**：它表达"这个版本已登记、但一点流量都不给"，
// 是灰度里最常见的起始状态（先发 0% 验证实例起来，再放量）。只有权重
// 全为 0 时才返回空表——那种表没有可执行语义，让调用方回落到不分流。
func NormalizeSplits(in []Split) []Split {
	if len(in) == 0 {
		return nil
	}
	out := make([]Split, 0, len(in))
	index := make(map[string]int, len(in))
	for _, s := range in {
		version := strings.TrimSpace(s.Version)
		if version == "" || s.Weight < 0 {
			continue
		}
		if s.Weight > maxSplitWeight {
			s.Weight = maxSplitWeight
		}
		if i, ok := index[version]; ok {
			out[i].Weight += s.Weight
			continue
		}
		index[version] = len(out)
		out = append(out, Split{Version: version, Weight: s.Weight})
	}
	if SplitTotal(out) <= 0 {
		return nil
	}
	return out
}

// maxSplitWeight 是单条分流的权重上限，与实例权重保持同一量级。
const maxSplitWeight = 10000

// SplitTotal 返回有效权重的总和。
func SplitTotal(splits []Split) int {
	total := 0
	for _, s := range splits {
		if s.Weight > 0 {
			total += s.Weight
		}
	}
	return total
}

func specificity(r *Route) int {
	n := len(r.Methods)
	if r.Host != "" {
		n += 4
	}
	if len(r.Headers) > 0 {
		n += len(r.Headers) * 2
	}
	if len(r.Query) > 0 {
		n += len(r.Query)
	}
	return n
}

// maxHostLen 是 Host 条件的长度上限（DNS 名称上限）。
const maxHostLen = 253

// NormalizeHost 规范化主机匹配条件。
//
// 空字符串表示"匹配任意主机"；非空时只接受域名或 IP，允许前置 "*." 表示
// 匹配任意子域（*.example.com 匹配 a.example.com，不匹配 example.com）。
// 不接受协议、端口、路径：Host 是独立维度，带端口会把请求 Host 与规则永远
// 比不相等，而页面上看不出哪里错了。
func NormalizeHost(raw string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(raw))
	if h == "" {
		return "", nil
	}
	if len(h) > maxHostLen {
		return "", fmt.Errorf("Host 过长（上限 %d 字符）", maxHostLen)
	}
	if strings.ContainsAny(h, "/\\?#@") {
		return "", fmt.Errorf("Host 不能包含协议、路径或查询串")
	}
	if strings.Contains(h, ":") {
		return "", fmt.Errorf("Host 不能包含端口或 IPv6 地址")
	}
	base := h
	if strings.HasPrefix(h, "*.") {
		base = strings.TrimPrefix(h, "*.")
	}
	if base == "" {
		return "", fmt.Errorf("Host 通配符后必须有域名")
	}
	for _, label := range strings.Split(base, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("Host 标签为空或过长")
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", fmt.Errorf("Host 标签不能以连字符开头或结尾")
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", fmt.Errorf("Host 只能包含字母、数字、连字符与点")
			}
		}
	}
	return h, nil
}

// MatchHost 判断请求 Host 是否命中规则主机（pattern 需已规范化）。
func MatchHost(pattern, host string) bool {
	if pattern == "" {
		return true
	}
	h := hostOnly(host)
	if h == "" {
		return false
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := pattern[1:] // ".example.com"
		return len(h) > len(suffix) && strings.HasSuffix(h, suffix)
	}
	return h == pattern
}

// hostOnly 取请求 Host 的主机部分：小写、去端口与末尾点。
func hostOnly(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "[") {
		if i := strings.IndexByte(h, ']'); i > 0 {
			h = h[1:i]
		}
	} else if i := strings.LastIndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	return strings.TrimSuffix(h, ".")
}

// candidatePrefixes 生成从具体到泛化的前缀序列。
// /api/v1/user/1 → /api/v1/user/1, /api/v1/user, /api/v1, /
func candidatePrefixes(path string) []string {
	if path == "" {
		return []string{"/"}
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	out := make([]string, 0, 8)
	cur := path
	for cur != "" && cur != "/" {
		out = append(out, cur)
		i := strings.LastIndex(cur, "/")
		if i <= 0 {
			break
		}
		cur = cur[:i]
	}
	out = append(out, "/")
	return out
}

func normPrefix(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}
