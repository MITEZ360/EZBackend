// Package routemanage 提供路由目录：把进程实际注册的路由、代码里声明的
// 鉴权策略，与人工维护的说明（作用、备注、请求示例）合并成分页列表。
//
// catalog.yaml 只承担说明性内容：鉴权方式与权限点以 routekit 注册表为准，
// 目录里即使写错也不会影响运行时判定，最多在页面上显示"未登记"。
package routemanage

import (
	_ "embed"
	"fmt"
	"net/http"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

//go:embed catalog.yaml
var catalogRaw []byte

// Meta 单条路由的元数据。
type Meta struct {
	Method string `yaml:"method" json:"-"`
	Path   string `yaml:"path" json:"-"`
	Group  string `yaml:"group" json:"group"`
	Title  string `yaml:"title" json:"title"`
	Desc   string `yaml:"desc" json:"desc"`
	// Perm/Public/Auth 仅为兼容旧目录保留：页面展示的鉴权信息已改由运行时
	// 声明提供，这些字段不再参与任何判断。
	Perm   string `yaml:"perm" json:"perm"`
	Public bool   `yaml:"public" json:"public"`
	Auth   string `yaml:"auth" json:"auth"`
	Query  string `yaml:"query" json:"-"`
	Body   string `yaml:"body" json:"-"`
}

// key 用于把运行时路由与元数据对齐。
func key(method, path string) string { return strings.ToUpper(method) + " " + path }

// parseCatalog 解析原始 YAML，供加载与单测共用。
func parseCatalog(raw []byte) ([]Meta, error) {
	var list []Meta
	if err := yaml.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// loadCatalog 解析内置目录。解析失败属于打包错误，启动期直接 panic，
// 避免管理端静默展示一份空目录。
func loadCatalog() map[string]Meta {
	list, err := parseCatalog(catalogRaw)
	if err != nil {
		panic(fmt.Sprintf("解析路由目录失败: %v", err))
	}
	out := make(map[string]Meta, len(list))
	for _, m := range list {
		if m.Method == "" || m.Path == "" {
			continue
		}
		out[key(m.Method, m.Path)] = m
	}
	return out
}

// buildExample 生成可直接复制执行的 curl 示例。
//
// 请求头由路由的真实挂载分组决定，而不是目录里的声明——示例写错认证方式
// 比没有示例更浪费排查时间。凭据一律用占位符，避免过期或泄露。
func buildExample(m Meta, r routekit.Route, baseURL string) string {
	src := m.Path
	if src == "" {
		src = r.Path
	}
	path := fillPathParams(src)
	url := strings.TrimRight(baseURL, "/") + path
	if m.Query != "" {
		url += "?" + m.Query
	}

	var b strings.Builder
	b.WriteString("curl -X ")
	b.WriteString(strings.ToUpper(m.Method))
	b.WriteString(" '")
	b.WriteString(url)
	b.WriteString("'")

	switch {
	case r.Group == routekit.GroupOpen:
		b.WriteString(" \\\n  -H 'X-API-Key: <api_key>'")
	case r.Kind == routekit.KindAnon:
		// 匿名接口不带认证头，示例才和实际情况一致。
	default:
		b.WriteString(" \\\n  -H 'Authorization: Bearer <access_token>'")
	}
	if m.Body != "" {
		b.WriteString(" \\\n  -H 'Content-Type: application/json'")
		b.WriteString(" \\\n  -d '")
		b.WriteString(strings.TrimSpace(m.Body))
		b.WriteString("'")
	}
	return b.String()
}

// fillPathParams 把 Gin 的路径参数替换成有意义的样例值。
func fillPathParams(path string) string {
	repl := strings.NewReplacer(
		":id", "9f1c2c4e-8f3a-4b6d-9c2e-6d5a1b7c8e90",
		":name", "wechat",
		":code", "user_status",
		":filepath", "logo.png",
		":any", "index.html",
		"*filepath", "logo.png",
		"*any", "index.html",
		"*path", "demo",
	)
	return repl.Replace(path)
}

// methodRank 让同一路径下的方法按「读→写→删」排列，符合阅读习惯。
func methodRank(m string) int {
	switch strings.ToUpper(m) {
	case http.MethodGet:
		return 0
	case http.MethodHead:
		return 1
	case http.MethodPost:
		return 2
	case http.MethodPut:
		return 3
	case http.MethodPatch:
		return 4
	case http.MethodDelete:
		return 5
	}
	return 9
}
