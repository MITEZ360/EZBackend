package routekit

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// Override 是后台对某条路由鉴权方式的覆盖。
//
// 只存"与代码默认不同的部分"：没有覆盖行就完全按代码声明的策略执行，
// 因此数据库丢失或模块被裁掉时，最坏情况退回默认值，而不是退回"全部放开"。
type Override struct {
	Method string
	Path   string
	Kind   string
	Perm   string
	// Reason 覆盖为 public 时可补充理由，留空则沿用代码里的理由。
	Reason string
}

// Settable 判断一个档位能否由后台设置。
//
// anon 故意不在列表里：它表示"必须放开的匿名"，由代码锁定，后台不能把别的
// 接口改成 anon 来绕过审核——否则"匿名"就成了一条随手可用的免检通道。
var settable = map[string]bool{
	KindPublic: true,
	KindSelf:   true,
	KindPerm:   true,
	KindAPIKey: true,
}

// ValidateOverride 校验一条覆盖是否合法，并补全可由默认值推断的字段。
//
// def 是这条路由的代码默认策略；返回修正后的覆盖值。
func ValidateOverride(o Override, def Route) (Override, error) {
	if def.Method == "" {
		return o, fmt.Errorf("路由 %s %s 不存在（可能已改名或删除）", o.Method, o.Path)
	}
	if def.Fixed {
		return o, fmt.Errorf("该接口的鉴权方式已固定，不允许修改")
	}
	if !settable[o.Kind] {
		return o, fmt.Errorf("不支持的鉴权方式 %q（可选 public / self / perm / api_key）", o.Kind)
	}
	// 开放分组的接口只能要求密钥：它没有用户会话这一层，配成 self/perm
	// 会让判定落到"任意有效密钥"，与 api_key 的差别只剩文案，容易误导。
	if def.Group == GroupOpen && o.Kind != KindAPIKey && o.Kind != KindPublic {
		return o, fmt.Errorf("开放分组只支持 api_key 或 public")
	}
	// 公开分组的接口没有登录态可判，不能要求权限点或登录。
	if def.Group == GroupPublic && (o.Kind == KindPerm || o.Kind == KindSelf) {
		return o, fmt.Errorf("公开分组不支持要求身份（该分组按 IP 限流、不解析用户令牌）")
	}
	if o.Perm == "" && (o.Kind == KindPerm || o.Kind == KindAPIKey) {
		o.Perm = def.Perm
	}
	if (o.Kind == KindPerm || o.Kind == KindAPIKey) && strings.TrimSpace(o.Perm) == "" {
		return o, fmt.Errorf("鉴权方式 %s 需要权限点", o.Kind)
	}
	if o.Kind == KindPublic {
		o.Perm = ""
		if strings.TrimSpace(o.Reason) == "" {
			o.Reason = def.Reason
		}
		if strings.TrimSpace(o.Reason) == "" {
			return o, fmt.Errorf("改为公开访问必须填写理由")
		}
	}
	return o, nil
}

// policyIndex 是 method → path → Policy 的两级索引，避免每请求拼接字符串。
type policyIndex map[string]map[string]Policy

func newIndex() *policyIndex {
	idx := make(policyIndex)
	return &idx
}

func (i *policyIndex) set(method, path string, pol Policy) {
	m := (*i)[method]
	if m == nil {
		m = map[string]Policy{}
		(*i)[method] = m
	}
	m[path] = pol
}

func (i *policyIndex) get(method, path string) (Policy, bool) {
	if i == nil {
		return Policy{}, false
	}
	m, ok := (*i)[method]
	if !ok {
		return Policy{}, false
	}
	p, ok := m[path]
	return p, ok
}

// Source 说明一条路由当前策略来自哪里，供管理页面展示。
const (
	SourceDefault  = "default"
	SourceOverride = "override"
)

// Resolver 维护「代码默认 + 后台覆盖」的当前策略。
//
// 读取路径无锁：两个 atomic 指针分别指向不可变索引，更新时整体替换。
// 鉴权是每个请求都要走的路径，不能在这里出现互斥锁或分配。
type Resolver struct {
	reg       *Registry
	defaults  atomic.Pointer[policyIndex]
	overrides atomic.Pointer[policyIndex]
}

// NewResolver 创建解析器并载入代码默认值。reg 可为 nil（测试场景）。
func NewResolver(reg *Registry) *Resolver {
	r := &Resolver{reg: reg}
	// 先放一个空索引：没有 routemanage 模块（也不会有覆盖表）的发行版
	// 从不调用 SetOverrides，若这里留 nil，Count 之类的读取会在启动时崩。
	r.overrides.Store(newIndex())
	r.Rebuild()
	return r
}

// Rebuild 从注册表重建默认值索引。必须在引擎装配完成后调用一次。
func (r *Resolver) Rebuild() {
	idx := newIndex()
	if r.reg != nil {
		for method, paths := range r.reg.Defaults() {
			for path, pol := range paths {
				idx.set(method, path, pol)
			}
		}
	}
	r.defaults.Store(idx)
}

// Registry 返回底层注册表，供管理端核对声明。
func (r *Resolver) Registry() *Registry { return r.reg }

// SetOverrides 整体替换覆盖集合。固定策略的路由会被过滤掉：即使数据库里
// 存在历史遗留的覆盖行，也不会作用到写死的接口上。
func (r *Resolver) SetOverrides(list []Override) int {
	idx := newIndex()
	applied := 0
	for _, o := range list {
		if r.reg != nil {
			if def, ok := r.reg.Lookup(o.Method, o.Path); ok && def.Fixed {
				continue
			}
		}
		if !settable[o.Kind] {
			continue
		}
		pol := Policy{Kind: o.Kind, Perm: o.Perm, Reason: o.Reason}
		// 指向同一条路由的覆盖保留代码里的理由文本与分组，页面才能解释清楚，
		// 鉴权闸门也才知道该按哪个分组判定身份类型。
		if def, ok := r.reg.Lookup(o.Method, o.Path); ok {
			pol.Group = def.Group
			if pol.Reason == "" {
				pol.Reason = def.Reason
			}
		}
		idx.set(o.Method, o.Path, pol)
		applied++
	}
	r.overrides.Store(idx)
	return applied
}

// Resolve 返回一条路由当前生效的策略。第二个返回值为 false 表示既没有
// 覆盖也没有声明——调用方必须拒绝（fail-closed），不能放行。
func (r *Resolver) Resolve(method, path string) (Policy, string, bool) {
	if p, ok := r.overrides.Load().get(method, path); ok {
		return p, SourceOverride, true
	}
	if p, ok := r.defaults.Load().get(method, path); ok {
		return p, SourceDefault, true
	}
	return Policy{}, "", false
}

// Default 返回代码声明的策略，供页面展示"原始值"。
func (r *Resolver) Default(method, path string) (Policy, bool) {
	return r.defaults.Load().get(method, path)
}

// Count 返回当前生效的覆盖条数。
func (r *Resolver) Count() int {
	idx := r.overrides.Load()
	if idx == nil {
		return 0
	}
	var n int
	for _, m := range *idx {
		n += len(m)
	}
	return n
}
