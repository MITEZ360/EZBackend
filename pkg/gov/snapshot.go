// Package gov 是服务治理面的运行时库：快照、路由匹配、负载均衡、限流与熔断。
//
// 它不依赖 internal 下的任何包，因为控制面模块与网关（含未来的独立
// tenon-gateway 二进制）都要用它。所有类型都是纯数据结构，可安全地在
// 进程间用 JSON 传输。
package gov

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"sync/atomic"
)

// 分区键。数据面按分区判断自己缺哪一块，轮询只比全局号。
const (
	PartRoute    = "route"
	PartRegistry = "registry"
	// PartConfigPrefix 后接命名空间，如 config:default；
	// 带环境覆盖时为 config:<namespace>@<env>。
	PartConfigPrefix = "config:"
	// ConfigEnvSep 分隔命名空间与环境。命名空间与环境标识都不允许 @，
	// 解析无歧义。
	ConfigEnvSep = "@"
)

// ConfigPartKey 返回命名空间（可带环境）对应的快照分区键与发布域。
// env 为空表示所有环境共享的基础层。
func ConfigPartKey(namespace, env string) string {
	key := PartConfigPrefix + namespace
	if env = strings.TrimSpace(env); env != "" {
		key += ConfigEnvSep + env
	}
	return key
}

// ParseConfigPart 解析配置分区键，返回命名空间与环境（基础层为空）。
func ParseConfigPart(key string) (namespace, env string, ok bool) {
	if !strings.HasPrefix(key, PartConfigPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(key, PartConfigPrefix)
	if rest == "" {
		return "", "", false
	}
	if i := strings.LastIndex(rest, ConfigEnvSep); i >= 0 {
		ns, e := rest[:i], rest[i+1:]
		if ns == "" || e == "" {
			return "", "", false
		}
		return ns, e, true
	}
	return rest, "", true
}

// Snapshot 是一次完整的治理配置视图。
//
// 它必须不可变：任何更新都构造新对象后整体替换，绝不原地修改字段，
// 否则正在处理请求的 goroutine 会读到半新半旧的状态。
type Snapshot struct {
	GlobalRev int64           `json:"globalRev"`
	Parts     map[string]Part `json:"parts"`
}

// Part 是一个分区的载荷。Payload 保持原始 JSON，由消费方按需解码一次。
type Part struct {
	Rev      int64           `json:"rev"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

// Route 是控制面编译后的转发规则。
type Route struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Priority int    `json:"priority"`
	// Host 是可选的主机匹配条件：空表示任意主机；支持精确域名与 *.example.com 通配子域。
	Host    string            `json:"host,omitempty"`
	Prefix  string            `json:"prefix"`
	Methods []string          `json:"methods,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Query   map[string]string `json:"query,omitempty"`

	Service string `json:"service"`
	// Version 是"只转发到这个版本"，等价于只有一条 100% 的 Split。
	// Splits 非空时以 Splits 为准，Version 被忽略（控制面在保存时已清空）。
	Version string `json:"version,omitempty"`
	// Splits 是按实例版本分流的权重表，用于灰度放量与蓝绿切换。
	// 权重只表达比例，不要求和为 100：1:99 与 10:990 等价。
	Splits    []Split `json:"splits,omitempty"`
	Weight    int     `json:"weight"`
	Strip     bool    `json:"strip"`
	TimeoutMs int     `json:"timeoutMs"`
	Retries   int     `json:"retries"`
}

// Split 是一条按版本分流的分配项。
//
// 版本对应实例上自报的 Version，与 Kubernetes 的 subset、Istio
// VirtualService 的 destination weight 是同一个概念：先按版本分流，
// 再在版本内部按实例权重轮询。
type Split struct {
	Version string `json:"version"`
	Weight  int    `json:"weight"`
}

// RoutePayload 是 route 分区的载荷。
type RoutePayload struct {
	Rev    int64   `json:"rev"`
	Routes []Route `json:"routes"`
}

// Instance 是服务实例的运行时视图。
type Instance struct {
	ID      string            `json:"id"`
	Addr    string            `json:"addr"`
	Version string            `json:"version,omitempty"`
	Zone    string            `json:"zone,omitempty"`
	Weight  int               `json:"weight"`
	Labels  map[string]string `json:"labels,omitempty"`
}

// Service 是一个服务及其在线实例。
type Service struct {
	Name      string     `json:"name"`
	Instances []Instance `json:"instances"`
}

// RegistryPayload 是 registry 分区的载荷。
type RegistryPayload struct {
	Rev      int64              `json:"rev"`
	Services map[string]Service `json:"services"`
}

// ConfigItem 是配置中心下发给进程的一项配置。
//
// Scope/Service 随载荷一起下发、由客户端过滤：global（或空）对所有订阅方
// 生效，service 仅对 Service 指定的服务生效。服务端不按订阅方裁剪载荷，
// 同一命名空间的快照对所有数据面保持同一份内容指纹，304 与缓存才不会互相打架。
type ConfigItem struct {
	Value     string `json:"value"`
	Type      string `json:"type"`
	Encrypted bool   `json:"encrypted"`
	Scope     string `json:"scope,omitempty"`
	Service   string `json:"service,omitempty"`
}

// ConfigPayload 是一个命名空间（可带环境）的配置视图。
//
// Env 为空表示所有环境共享的基础层；非空是该环境的覆盖层，客户端按
// 自身环境选择并叠在基础层之上。
type ConfigPayload struct {
	Rev       int64                 `json:"rev"`
	Namespace string                `json:"namespace"`
	Env       string                `json:"env,omitempty"`
	Items     map[string]ConfigItem `json:"items"`
}

// Checksum 返回字节串的 SHA-256，用于校验快照完整性。
func Checksum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Fingerprint 是整个快照内容的指纹，由"分区键 + 分区校验和"排序后算出。
//
// 数据面用它判断"变了没有"，而不是用全局版本号。原因有两条：
//  1. registry 分区的内容会随时间变化——实例超时下线不需要任何写操作，
//     版本号不会跟着动，拿版本号做 304 判据会让数据面永远看到旧实例表；
//  2. 发布不改变内容时（例如原样重发一份路由）不应该波及所有数据面。
//
// 指纹只覆盖内容，不覆盖版本号，所以"版本号变了但内容一样"就是 304。
func (s *Snapshot) Fingerprint() string {
	if s == nil {
		return ""
	}
	keys := make([]string, 0, len(s.Parts))
	for k := range s.Parts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(s.Parts[k].Checksum))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Store 是进程内的原子快照容器。
//
// 读路径只有一次 atomic load，没有锁、没有拷贝，这是网关能保持低延迟的前提。
type Store struct {
	ptr atomic.Pointer[Snapshot]
}

// Load 返回当前快照；尚未加载时返回空快照而不是 nil，调用方无需判空。
func (s *Store) Load() *Snapshot {
	if p := s.ptr.Load(); p != nil {
		return p
	}
	return &Snapshot{Parts: map[string]Part{}}
}

// Store 原子替换快照。
func (s *Store) Store(v *Snapshot) {
	if v == nil {
		return
	}
	if v.Parts == nil {
		v.Parts = map[string]Part{}
	}
	s.ptr.Store(v)
}

// Part 取出指定分区，不存在时返回 false。
func (s *Snapshot) Part(key string) (Part, bool) {
	if s == nil || s.Parts == nil {
		return Part{}, false
	}
	p, ok := s.Parts[key]
	return p, ok
}

// Routes 解码 route 分区。解码失败说明快照损坏，调用方应保留旧视图。
func (s *Snapshot) Routes() (RoutePayload, bool) {
	p, ok := s.Part(PartRoute)
	if !ok {
		return RoutePayload{}, false
	}
	var out RoutePayload
	if err := json.Unmarshal(p.Payload, &out); err != nil {
		return RoutePayload{}, false
	}
	return out, true
}

// Registry 解码 registry 分区。
func (s *Snapshot) Registry() (RegistryPayload, bool) {
	p, ok := s.Part(PartRegistry)
	if !ok {
		return RegistryPayload{}, false
	}
	var out RegistryPayload
	if err := json.Unmarshal(p.Payload, &out); err != nil {
		return RegistryPayload{}, false
	}
	return out, true
}

// Config 解码指定命名空间的基础层（所有环境共享）。
func (s *Snapshot) Config(namespace string) (ConfigPayload, bool) {
	return s.ConfigEnv(namespace, "")
}

// ConfigEnv 解码指定命名空间在指定环境下的配置视图，env 为空是基础层。
func (s *Snapshot) ConfigEnv(namespace, env string) (ConfigPayload, bool) {
	p, ok := s.Part(ConfigPartKey(namespace, env))
	if !ok {
		return ConfigPayload{}, false
	}
	var out ConfigPayload
	if err := json.Unmarshal(p.Payload, &out); err != nil {
		return ConfigPayload{}, false
	}
	return out, true
}
