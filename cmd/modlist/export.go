// 模块结构导出：把模块注册表与源码里声明的权限点序列化成 JSON。
//
// 用途不是给人看，是给构建期校验脚本读。前端要证明"我写的菜单路径有页面、
// 我写的权限点后端真的声明过"，就必须拿到后端的结构，而不是再维护一份
// 手写清单——那正是前面几轮砍掉的东西。
package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// permDecl 匹配权限点的两种声明形态：
//
//	Perm:  "system:user:create"      ← 菜单/按钮声明
//	.Perm("system:user:list")        ← 路由鉴权声明
//
// 只认这两种，是为了避免把日志文案、示例字符串里的 x:y:z 也算成权限点。
var permDecl = regexp.MustCompile(`(?:Perm:\s*|\.Perm\()"([A-Za-z0-9._:-]+)"`)

type modelMenu struct {
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
	Name   string `json:"name"`
	Type   string `json:"type,omitempty"`
	Path   string `json:"path,omitempty"`
	Perm   string `json:"perm,omitempty"`
}

type modelJob struct {
	Name    string `json:"name"`
	Cron    string `json:"cron,omitempty"`
	Handler string `json:"handler"`
	Remark  string `json:"remark,omitempty"`
}

type modelSpec struct {
	Name      string      `json:"name"`
	Pkg       string      `json:"pkg"`
	Label     string      `json:"label"`
	AlwaysOn  bool        `json:"alwaysOn"`
	DependsOn []string    `json:"dependsOn"`
	Models    []string    `json:"models"`
	Menus     []modelMenu `json:"menus"`
	Jobs      []modelJob  `json:"jobs"`
}

type modelDoc struct {
	// Modules 是本二进制注册的全部模块（与产品无关，始终是全集）。
	Modules []modelSpec `json:"modules"`
	// Perms 是后端声明过的全部权限点，来自源码扫描而非注册表：
	// 路由级权限点在 Setup 里才注册，拿不到装配上下文就取不到。
	Perms []string `json:"perms"`
}

// buildModel 组装导出文档。root 是仓库根（含 internal/modules）。
func buildModel(root string) modelDoc {
	all := modulekit.All()
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })

	doc := modelDoc{Modules: make([]modelSpec, 0, len(all))}
	for _, s := range all {
		ms := modelSpec{
			Name: s.Name, Pkg: s.Pkg, Label: s.Label,
			AlwaysOn: s.AlwaysOn, DependsOn: s.DependsOn,
			Menus: make([]modelMenu, 0, len(s.Menus)),
			Jobs:  make([]modelJob, 0, len(s.Jobs)),
		}
		if ms.DependsOn == nil {
			ms.DependsOn = []string{}
		}
		ms.Models = make([]string, 0, len(s.Models))
		for _, m := range s.Models {
			if m == nil {
				continue
			}
			t := reflect.TypeOf(m)
			for t.Kind() == reflect.Pointer {
				t = t.Elem()
			}
			if t.Name() != "" {
				ms.Models = append(ms.Models, t.Name())
			}
		}
		for _, m := range s.Menus {
			ms.Menus = append(ms.Menus, modelMenu{
				ID: m.ID, Parent: m.Parent, Name: m.Name,
				Type: m.Type, Path: m.Path, Perm: m.Perm,
			})
		}
		for _, j := range s.Jobs {
			ms.Jobs = append(ms.Jobs, modelJob{
				Name: j.Name, Cron: j.Cron, Handler: j.Handler, Remark: j.Remark,
			})
		}
		doc.Modules = append(doc.Modules, ms)
	}

	doc.Perms = scanPerms(filepath.Join(root, "internal", "modules"))
	return doc
}

// scanPerms 扫描业务模块源码里的权限点声明。
//
// 跳过 _test.go：测试里会故意写错权限点来验证拒绝分支，不该进全集。
func scanPerms(dir string) []string {
	set := map[string]struct{}{}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for _, m := range permDecl.FindAllSubmatch(b, -1) {
			set[string(m[1])] = struct{}{}
		}
		return nil
	})

	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// writeModelJSON 把模型写到 w，缩进输出便于人工 diff。
func writeModelJSON(path string, doc modelDoc) error {
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if path == "" || path == "-" {
		_, err = os.Stdout.Write(b)
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
