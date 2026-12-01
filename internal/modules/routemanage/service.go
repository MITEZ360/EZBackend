package routemanage

import (
	"context"
	"sort"
	"strings"

	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// Entry 是管理端列表的一行：运行时鉴权声明 + 目录里的业务说明。
//
// 鉴权相关的字段（Kind/Perm/Group）全部来自 routekit 注册表，即代码里
// 声明的策略；catalog.yaml 只提供作用、备注与请求示例。两侧分开之后，
// 页面上的"这条接口受什么保护"不可能与运行时不一致。
type Entry struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	// Name 末级处理器名，便于对照代码。
	Name string `json:"name,omitempty"`
	// Group 业务分组（来自目录），用于筛选。
	Group string `json:"group"`
	// GroupKind 挂载分组：public / authed / open。
	GroupKind string `json:"groupKind"`
	// Kind 鉴权方式：anon / self / perm。
	Kind string `json:"kind"`
	// Perm 权限点；开放接口里它同时是 API 密钥所需的 scope。
	Perm string `json:"perm,omitempty"`
	// Reason 匿名理由，只有 anon 有值。
	Reason string `json:"reason,omitempty"`
	Module string `json:"module"`
	Title  string `json:"title"`
	Desc   string `json:"desc"`
	// Example 完整请求示例（curl，含认证头与请求体）。
	Example string `json:"example"`
	// Registered 为 false 表示目录里没有这条路由，说明需要补 catalog.yaml。
	Registered bool `json:"registered"`
	// Grantable 为 false 表示这条路由要求的权限点没有对应的菜单项，
	// 角色授权树里勾不到它——除了超级管理员，谁都无法获得该权限。
	// 这是"接口受控但没人能授权"的隐性断链，必须在页面上露出来。
	Grantable bool `json:"grantable"`
	// Fixed 为 true 时页面不允许调整鉴权方式。
	Fixed bool `json:"fixed"`
	// Source 取值 default / override，表示当前值来自代码还是后台覆盖。
	Source string `json:"source"`
	// DefaultKind/DefaultPerm 是代码声明，页面据此提供"恢复默认"。
	DefaultKind string `json:"defaultKind"`
	DefaultPerm string `json:"defaultPerm,omitempty"`
	// Stale 为 true 表示覆盖行指向的路由已不存在。
	Stale bool `json:"stale,omitempty"`
}

// Query 列表筛选条件。
type Query struct {
	Page     int
	PageSize int
	Keyword  string
	Method   string
	Group    string
	Kind     string
}

// GroupStat 分组数量统计，供前端筛选下拉展示。
type GroupStat struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Page 分页结果。
type Page struct {
	List     []Entry `json:"list"`
	Total    int     `json:"total"`
	Page     int     `json:"page"`
	PageSize int     `json:"pageSize"`
	// Registered/Unregistered 用于提示目录维护完整度。
	Registered   int `json:"registered"`
	Unregistered int `json:"unregistered"`
	// Anon/Self/Perm 是鉴权方式分布：匿名越多，需要复核的攻击面越大。
	Anon int `json:"anon"`
	Self int `json:"self"`
	Perm int `json:"perm"`
	// Ungrantable 权限点没有菜单项、任何角色都授不出去的接口数。
	Ungrantable int         `json:"ungrantable"`
	Groups      []GroupStat `json:"groups"`
}

// Service 路由目录业务。
type Service struct {
	routes func() []routekit.Route
	metas  map[string]Meta
	// policy 负责鉴权覆盖的读写；为空表示本进程没有策略配置能力（模块被裁）。
	policy *PolicyService
	// perms 返回角色授权树里可勾选的权限点集合；为 nil 时不做可授权校验。
	perms func() map[string]struct{}
}

// NewService 创建服务。routes 延迟读取，保证 HTTP 引擎装配完成后才能拿到全量声明。
func NewService(routes func() []routekit.Route, perms func() map[string]struct{}) *Service {
	if routes == nil {
		routes = func() []routekit.Route { return nil }
	}
	return &Service{routes: routes, metas: loadCatalog(), perms: perms}
}

// List 合并运行时声明与目录元数据后分页返回。
//
// 目录中存在但运行时未注册的条目不会出现：以进程实际挂载为准，
// 避免配置了模块裁剪却仍显示未生效的接口。
func (s *Service) List(q Query, baseURL string) Page {
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.PageSize <= 0 {
		q.PageSize = 20
	}
	if q.PageSize > 200 {
		q.PageSize = 200
	}

	var grantable map[string]struct{}
	if s.perms != nil {
		grantable = s.perms()
	}

	// 覆盖与默认值的对照表：页面上的下拉、来源标签、恢复默认都靠它。
	polMap := map[string]PolicyRow{}
	if s.policy != nil {
		for _, p := range s.policy.List() {
			polMap[p.Method+" "+p.Path] = p
		}
	}

	all := make([]Entry, 0, len(s.routes()))
	for _, r := range s.routes() {
		meta, ok := s.metas[key(r.Method, r.Path)]
		e := Entry{
			Method:     strings.ToUpper(r.Method),
			Path:       r.Path,
			Name:       r.Handler,
			GroupKind:  r.Group,
			Kind:       r.Kind,
			Perm:       r.Perm,
			Reason:     r.Reason,
			Module:     r.Module,
			Registered: ok,
			Grantable:  true,
		}
		// 只有登录后接口依赖权限点授权；开放接口的 perm 是密钥 scope，
		// 由密钥自身的授予链路约束，不受角色树影响。
		if grantable != nil && r.Kind == routekit.KindPerm && r.Group == routekit.GroupAuthed {
			if _, ok := grantable[r.Perm]; !ok {
				e.Grantable = false
			}
		}
		e.Group, e.Title, e.Desc = meta.Group, meta.Title, meta.Desc
		if !ok {
			e.Group = guessGroup(r.Path)
			e.Title = "未登记路由"
			e.Desc = "该路由没有在 catalog.yaml 中登记，请在 internal/modules/routemanage/catalog.yaml 补充作用、备注与示例"
		}
		e.Example = buildExample(meta, r, baseURL)
		if p, ok := polMap[key(r.Method, r.Path)]; ok {
			e.Fixed, e.Source = p.Fixed, p.Source
			e.DefaultKind, e.DefaultPerm = p.DefaultKind, p.DefaultPerm
			e.Stale = p.Stale
			if p.Kind != "" {
				e.Kind, e.Perm = p.Kind, p.Perm
			}
		}
		all = append(all, e)
	}

	sortEntries(all)

	groupCount := map[string]int{}
	registered, unregistered := 0, 0
	anon, self, perm, ungrantable := 0, 0, 0, 0
	for _, e := range all {
		groupCount[e.Group]++
		switch e.Kind {
		case routekit.KindAnon:
			anon++
		case routekit.KindSelf:
			self++
		case routekit.KindPerm:
			perm++
		}
		if e.Registered {
			registered++
		} else {
			unregistered++
		}
		if !e.Grantable {
			ungrantable++
		}
	}
	groups := make([]GroupStat, 0, len(groupCount))
	for name, n := range groupCount {
		groups = append(groups, GroupStat{Name: name, Count: n})
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })

	filtered := filter(all, q)

	total := len(filtered)
	start := (q.Page - 1) * q.PageSize
	if start > total {
		start = total
	}
	end := start + q.PageSize
	if end > total {
		end = total
	}
	return Page{
		List:         filtered[start:end],
		Total:        total,
		Page:         q.Page,
		PageSize:     q.PageSize,
		Registered:   registered,
		Unregistered: unregistered,
		Anon:         anon,
		Self:         self,
		Perm:         perm,
		Ungrantable:  ungrantable,
		Groups:       groups,
	}
}

// WithPolicy 注入鉴权覆盖服务。返回自身便于在装配处链式调用。
func (s *Service) WithPolicy(p *PolicyService) *Service {
	s.policy = p
	return s
}

// Policies 返回接口清单与当前鉴权方式。
func (s *Service) Policies() []PolicyRow {
	if s.policy == nil {
		return nil
	}
	return s.policy.List()
}

// SetPolicy 调整某条接口的鉴权方式。
func (s *Service) SetPolicy(ctx context.Context, in SetInput, actor string) error {
	if s.policy == nil {
		return errs.Internal("策略配置未启用")
	}
	return s.policy.Set(ctx, in, actor)
}

// ResetPolicy 恢复某条接口的默认鉴权方式。
func (s *Service) ResetPolicy(ctx context.Context, method, path, actor string) error {
	if s.policy == nil {
		return errs.Internal("策略配置未启用")
	}
	return s.policy.Reset(ctx, method, path, actor)
}

// Methods 返回实际存在的方法集合，前端筛选下拉使用。
func (s *Service) Methods() []string {
	seen := map[string]bool{}
	for _, r := range s.routes() {
		seen[strings.ToUpper(r.Method)] = true
	}
	out := make([]string, 0, len(seen))
	for m := range seen {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func filter(all []Entry, q Query) []Entry {
	kw := strings.ToLower(strings.TrimSpace(q.Keyword))
	method := strings.ToUpper(strings.TrimSpace(q.Method))
	group := strings.TrimSpace(q.Group)
	kind := strings.TrimSpace(q.Kind)

	out := make([]Entry, 0, len(all))
	for _, e := range all {
		if method != "" && e.Method != method {
			continue
		}
		if group != "" && e.Group != group {
			continue
		}
		if kind != "" && e.Kind != kind {
			continue
		}
		if kw != "" && !matchKeyword(e, kw) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func matchKeyword(e Entry, kw string) bool {
	for _, s := range []string{e.Path, e.Method, e.Title, e.Desc, e.Perm, e.Group, e.Name, e.Module, e.Reason} {
		if strings.Contains(strings.ToLower(s), kw) {
			return true
		}
	}
	return false
}

// guessGroup 给未登记路由一个可读的分组，至少不显示成空白。
func guessGroup(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/open/"):
		return "开放接口"
	case strings.HasPrefix(path, "/api/v1/"):
		return "未分类"
	case path == "/healthz" || path == "/readyz" || path == "/metrics":
		return "系统内置"
	case strings.HasPrefix(path, "/uploads") || strings.HasPrefix(path, "/assets") || strings.HasPrefix(path, "/docs"):
		return "系统内置"
	}
	return "其他"
}

func sortEntries(list []Entry) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return methodRank(a.Method) < methodRank(b.Method)
	})
}
