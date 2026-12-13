package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// policySnapshotFile 保存全部接口的鉴权档位。
//
// 为什么需要它：档位是「代码声明 + 后台覆盖」两层合成的结果，改一行
// routekit.Public 就能让开放接口从「必须密钥」变成「匿名可读」。这类变更
// 不会报错，只会让按旧语义写的测试、文档、调用方一起失效——本项目已经
// 发生过一次（开放读接口改 public 后两个 e2e 用例静默失配）。
//
// 快照把档位变成显式契约：改档位必须先改快照，改的人必须想清楚影响。
const policySnapshotFile = "policy.snapshot.json"

// policySnapshotEntry 只保留与鉴权语义相关的字段，路径命名与页面一致，
// 改动 diff 一眼能看出是哪个接口、从什么档位变成了什么档位。
type policySnapshotEntry struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Module string `json:"module"`
	Group  string `json:"groupKind,omitempty"`
	Kind   string `json:"kind"`
	Perm   string `json:"perm,omitempty"`
	Fixed  bool   `json:"fixed,omitempty"`
}

// TestPolicySnapshot 校验运行期档位与快照一致。
//
// 更新方式：UPDATE_POLICY_SNAPSHOT=1 go test -run TestPolicySnapshot ./test/
func TestPolicySnapshot(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")

	// 显式要一页装得下全量：接口清单已按统一约定分页，默认 20 条会让快照
	// 只剩第一页——那样新增接口在第二页时快照对比根本发现不了。
	code, body := e.jsonCall(http.MethodGet, "/api/v1/routes/policies?page_size=500", nil, e.authHeaders())
	data := mustOK(t, code, body, "读取接口鉴权清单")
	list, ok := data["list"].([]any)
	if !ok {
		t.Fatalf("鉴权清单缺少 list：%v", data)
	}

	current := make([]policySnapshotEntry, 0, len(list))
	for _, raw := range list {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		current = append(current, policySnapshotEntry{
			Method: str(row["method"]),
			Path:   str(row["path"]),
			Module: str(row["module"]),
			Group:  str(row["groupKind"]),
			Kind:   str(row["kind"]),
			Perm:   str(row["perm"]),
			Fixed:  boolOf(row["fixed"]),
		})
	}
	sort.Slice(current, func(i, j int) bool {
		if current[i].Path != current[j].Path {
			return current[i].Path < current[j].Path
		}
		return current[i].Method < current[j].Method
	})

	encoded, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		t.Fatalf("序列化快照失败：%v", err)
	}
	encoded = append(encoded, '\n')

	path := filepath.Join("testdata", policySnapshotFile)
	if os.Getenv("UPDATE_POLICY_SNAPSHOT") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("创建快照目录失败：%v", err)
		}
		if err := os.WriteFile(path, encoded, 0o644); err != nil {
			t.Fatalf("写入快照失败：%v", err)
		}
		t.Logf("已更新档位快照：%s（%d 条）", path, len(current))
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取快照失败（首次运行请执行 UPDATE_POLICY_SNAPSHOT=1 go test -run TestPolicySnapshot ./test/）：%v", err)
	}

	var before []policySnapshotEntry
	if err := json.Unmarshal(want, &before); err != nil {
		t.Fatalf("快照格式损坏：%v", err)
	}

	if diff := diffPolicies(before, current); diff != "" {
		t.Fatalf("接口鉴权档位与快照不一致：\n%s\n确认变更符合预期后执行 UPDATE_POLICY_SNAPSHOT=1 go test -run TestPolicySnapshot ./test/ 并同步 docs/api.md", diff)
	}
}

// diffPolicies 输出可读差异：只列增删与字段变化，避免整表刷屏。
func diffPolicies(before, after []policySnapshotEntry) string {
	key := func(e policySnapshotEntry) string { return e.Method + " " + e.Path }
	old := make(map[string]policySnapshotEntry, len(before))
	for _, e := range before {
		old[key(e)] = e
	}
	now := make(map[string]policySnapshotEntry, len(after))
	for _, e := range after {
		now[key(e)] = e
	}

	var out string
	for k, e := range now {
		prev, ok := old[k]
		if !ok {
			out += fmt.Sprintf("  新增接口 %s（%s，%s）\n", k, e.Kind, e.Module)
			continue
		}
		if prev != e {
			out += fmt.Sprintf("  档位变化 %s：%s/%s → %s/%s\n", k, prev.Group, prev.Kind, e.Group, e.Kind)
		}
	}
	for k := range old {
		if _, ok := now[k]; !ok {
			out += fmt.Sprintf("  接口消失 %s\n", k)
		}
	}
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func boolOf(v any) bool {
	b, _ := v.(bool)
	return b
}
