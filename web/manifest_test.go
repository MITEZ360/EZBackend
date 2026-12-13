package web

import (
	"strings"
	"testing"
)

// TestParseManifest 覆盖正常清单与两类坏输入：JSON 语法错误、字段类型不符。
// 清单是启动自检的输入，解析失败必须报错而不是退化成"空清单 = 全量"。
func TestParseManifest(t *testing.T) {
	m, err := ParseManifest([]byte(`{"product":"tenon-base","modules":["auth","user"]}`))
	if err != nil {
		t.Fatalf("解析合法清单失败: %v", err)
	}
	if m.Product != "tenon-base" || len(m.Modules) != 2 || m.Modules[0] != "auth" {
		t.Fatalf("清单字段不符: %+v", m)
	}

	if _, err := ParseManifest([]byte(`{`)); err == nil {
		t.Fatal("坏 JSON 应报错")
	}
	if _, err := ParseManifest([]byte(`{"modules":"auth"}`)); err == nil || !strings.Contains(err.Error(), "modules") {
		t.Fatalf("字段类型错误应报错并指出字段，实际: %v", err)
	}
}
