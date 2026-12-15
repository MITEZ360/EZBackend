package utils

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MITEZ360/tenon/pkg/errs"
)

func TestMask(t *testing.T) {
	if got := MaskPhone("13712345678"); got != "137****5678" {
		t.Fatalf("手机号脱敏错误: %s", got)
	}
	if got := MaskPhone("123"); got != "***" {
		t.Fatalf("短号码应整体脱敏: %s", got)
	}
	if got := MaskEmail("alice@example.com"); got != "al***@example.com" {
		t.Fatalf("邮箱脱敏错误: %s", got)
	}
	if got := MaskEmail("invalid"); got != "***" {
		t.Fatalf("非法邮箱应整体脱敏: %s", got)
	}
	if got := MaskSecret("1234567890abcdef"); got == "1234567890abcdef" {
		t.Fatal("密钥应被脱敏")
	}
}

func TestBuildTree(t *testing.T) {
	type node struct {
		ID       string
		ParentID string
		Name     string
		Children []*node
	}
	rows := []*node{
		{ID: "1", ParentID: "", Name: "root1"},
		{ID: "2", ParentID: "1", Name: "child1"},
		{ID: "3", ParentID: "1", Name: "child2"},
		{ID: "4", ParentID: "", Name: "root2"},
		{ID: "5", ParentID: "404", Name: "orphan"},
	}
	tree := BuildTree(rows, func(n *node) string { return n.ID },
		func(n *node) string { return n.ParentID },
		func(n *node, children []*node) { n.Children = children },
		func(id string) bool { return id == "" })
	if len(tree) != 2 {
		t.Fatalf("根节点数应为 2，实际 %d", len(tree))
	}
	if len(tree[0].Children) != 2 {
		t.Fatalf("root1 子节点应为 2，实际 %d", len(tree[0].Children))
	}
}

func TestRandomString(t *testing.T) {
	a := RandomString(16)
	b := RandomString(16)
	if len(a) != 16 || a == b {
		t.Fatalf("随机字符串异常: %q %q", a, b)
	}
	if strings.ContainsAny(a, " ") {
		t.Fatal("随机字符串不应包含空格")
	}
	if len(RandomToken(16)) < 16 {
		t.Fatal("令牌长度不足")
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[int64]string{0: "0 B", 512: "512 B", 2048: "2.0KB", 5 * 1024 * 1024: "5.0MB"}
	for in, want := range cases {
		if got := FormatBytes(in); got != want {
			t.Fatalf("FormatBytes(%d) = %s，期望 %s", in, got, want)
		}
	}
}

func TestSafeFilename(t *testing.T) {
	cases := map[string]string{
		"../../etc/passwd": "passwd",
		"a/b/c.txt":        "c.txt",
		`..\..\win.ini`:    "win.ini",
		"normal.pdf":       "normal.pdf",
	}
	for in, want := range cases {
		got := SafeFilename(in)
		if strings.ContainsAny(got, `/\`) || strings.Contains(got, "..") {
			t.Fatalf("文件名未净化: %q -> %q", in, got)
		}
		if want != "" && got != want {
			t.Fatalf("SafeFilename(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestUniqueStrings(t *testing.T) {
	got := UniqueStrings([]string{"a", "b", "a", "", "c", "b"})
	if len(got) != 3 {
		t.Fatalf("去重结果错误: %v", got)
	}
}

func TestTodayRange(t *testing.T) {
	start, end := TodayRange(time.Now())
	if !start.Before(end) || end.Sub(start) != 24*time.Hour {
		t.Fatalf("今日区间异常: %v ~ %v", start, end)
	}
	if start.Hour() != 0 || start.Minute() != 0 {
		t.Fatalf("起始时间应为零点: %v", start)
	}
	if DaysAgo(time.Now(), 7).After(time.Now()) {
		t.Fatal("DaysAgo 结果异常")
	}
}

func TestInt8Or(t *testing.T) {
	if got := Int8Or(nil, 1); got != 1 {
		t.Fatalf("nil 应返回默认值，实际 %d", got)
	}
	zero := int8(0)
	if got := Int8Or(&zero, 1); got != 0 {
		t.Fatalf("显式传 0 不应被默认值覆盖，实际 %d", got)
	}
	one := int8(1)
	if got := Int8Or(&one, 0); got != 1 {
		t.Fatalf("显式传 1 应原样返回，实际 %d", got)
	}
}

func TestMaskIfSet(t *testing.T) {
	if got := MaskIfSet(""); got != "" {
		t.Fatalf("空值应保持空，否则前端会误以为已配置: %q", got)
	}
	if got := MaskIfSet("secret"); got != MaskedPlaceholder {
		t.Fatalf("非空值应返回占位符，实际 %q", got)
	}
}

func TestRandomHex(t *testing.T) {
	a, err := RandomHex(16)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(a) != 32 {
		t.Fatalf("长度应为 2n=32，实际 %d: %q", len(a), a)
	}
	if strings.Trim(a, "0123456789abcdef") != "" {
		t.Fatalf("应只含小写十六进制字符: %q", a)
	}
	b, _ := RandomHex(16)
	if a == b {
		t.Fatal("两次生成不应相同")
	}
}

func TestTruncateRunes(t *testing.T) {
	cn := "任务执行失败：超时" // 9 个字符、27 字节
	if got := TruncateRunes(cn, 100); got != cn {
		t.Fatalf("未超长应原样返回: %q", got)
	}
	got := TruncateRunes(cn, 4)
	if got != "任务执行" {
		t.Fatalf("应按字符截断，实际 %q", got)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("截断结果不是合法 UTF-8: %q", got)
	}
	if got := TruncateRunes(cn, 0); got != "" {
		t.Fatalf("max<=0 应返回空串，实际 %q", got)
	}
	if got := TruncateRunes(cn, -1); got != "" {
		t.Fatalf("负数上限应返回空串，实际 %q", got)
	}
	if got := Truncate(cn, 4); got != "任务执行..." {
		t.Fatalf("展示截断应追加省略号，实际 %q", got)
	}
}

func TestOrDefault(t *testing.T) {
	if got := OrDefault("   ", "fallback"); got != "fallback" {
		t.Fatalf("空白应回落默认值，实际 %q", got)
	}
	if got := OrDefault("", "fallback"); got != "fallback" {
		t.Fatalf("空串应回落默认值，实际 %q", got)
	}
	if got := OrDefault(" value ", "fallback"); got != " value " {
		t.Fatalf("非空应原样保留（不裁剪），实际 %q", got)
	}
	if got := OrDefaultInt(0, 20); got != 20 {
		t.Fatalf("0 应回落默认值，实际 %d", got)
	}
	if got := OrDefaultInt(-3, 20); got != 20 {
		t.Fatalf("负数应回落默认值，实际 %d", got)
	}
	if got := OrDefaultInt(5, 20); got != 5 {
		t.Fatalf("正数应原样返回，实际 %d", got)
	}
}

func TestParseStringMap(t *testing.T) {
	// 历史数据里这些列可能为空、空对象或写坏了：一律视为「没有附加项」
	for _, raw := range []string{"", "   ", "{}", " { } ", "not-json", "[]", `{"a":1}`} {
		if got := ParseStringMap(raw); got != nil {
			t.Fatalf("ParseStringMap(%q) 应返回 nil，实际 %v", raw, got)
		}
	}
	got := ParseStringMap(` {"env":"prod","region":"cn"} `)
	if len(got) != 2 || got["env"] != "prod" || got["region"] != "cn" {
		t.Fatalf("解析结果错误: %v", got)
	}
}

func TestValidateIdent(t *testing.T) {
	if err := ValidateIdent("服务名", "pay-gateway_1.v2", 64); err != nil {
		t.Fatalf("合法标识不应报错: %v", err)
	}
	if err := ValidateIdent("服务名", "a", 1); err != nil {
		t.Fatalf("恰好等于上限应通过: %v", err)
	}
	cases := []struct {
		name string
		v    string
	}{
		{"空值", ""},
		{"超长", "a2345678901234567890123456789012345678901234567890123456789012345"},
		{"中划线开头", "-abc"},
		{"含斜杠", "a/b"},
		{"含空格", "a b"},
		{"含中文", "服务"},
	}
	for _, c := range cases {
		err := ValidateIdent("服务名", c.v, 64)
		if err == nil {
			t.Fatalf("%s(%q) 应校验失败", c.name, c.v)
		}
		var e *errs.Error
		if !errors.As(err, &e) || e.Code != errs.CodeValidation {
			t.Fatalf("%s 应返回校验错误，实际 %v", c.name, err)
		}
	}
}
