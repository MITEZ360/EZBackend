package job

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// 任务输出里有中文，截断必须落在 rune 边界上：按字节切会把最后一个字符劈成
// 半个 UTF-8，日志与页面上显示为乱码。
func TestTruncateKeepsRunesIntact(t *testing.T) {
	long := strings.Repeat("任务输出", 10) // 40 个字符、120 字节

	got := truncate(long, 7)
	if !utf8.ValidString(got) {
		t.Fatalf("截断结果不是合法 UTF-8: %q", got)
	}
	body := strings.TrimSuffix(got, "...(截断)")
	if n := utf8.RuneCountInString(body); n != 7 {
		t.Fatalf("期望保留 7 个字符，实际 %d 个: %q", n, body)
	}
	if !strings.HasSuffix(got, "...(截断)") {
		t.Fatalf("超长内容应带截断标注: %q", got)
	}

	// 未超长时原样返回，不能加标注也不能少字符
	short := "构建完成"
	if got := truncate(short, 7); got != short {
		t.Fatalf("未超长时不应改动内容: %q", got)
	}
	// 超长且正好落在多字节字符边界：保留 3 个字符后追加标注
	got = truncate(short, 3)
	body = strings.TrimSuffix(got, "...(截断)")
	if utf8.RuneCountInString(body) != 3 || !utf8.ValidString(body) {
		t.Fatalf("按字符数截断结果不符: %q", got)
	}
}
