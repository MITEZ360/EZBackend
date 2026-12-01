package news

import (
	"context"
	"strings"
	"testing"

	"github.com/MITEZ360/tenon/internal/model"
)

func TestNormalizeFormat(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", model.ContentFormatPlain, true},      // 老爬虫不传，按纯文本收
		{"   ", model.ContentFormatPlain, true},   //
		{"plain", model.ContentFormatPlain, true}, //
		{"PLAIN", model.ContentFormatPlain, true}, // 大小写不敏感
		{" Markdown ", model.ContentFormatMarkdown, true},
		{"html", model.ContentFormatHTML, true},
		{"richtext", "", false},  // 常见误标，必须拒绝而不是猜
		{"text/html", "", false}, // 带 mime 前缀也算错
		{"md", "", false},        // 缩写不认，避免两套别名长期并存
	}
	for _, c := range cases {
		got, ok := NormalizeFormat(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("NormalizeFormat(%q) = (%q,%v)，期望 (%q,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestPlainTextByFormat(t *testing.T) {
	md := "## 标题\n\n这是**正文**，含[链接](https://example.com)与 `code`。\n\n- 第一项\n- 第二项\n"
	got := PlainText(model.ContentFormatMarkdown, md)
	for _, bad := range []string{"##", "**", "](", "`"} {
		if strings.Contains(got, bad) {
			t.Fatalf("markdown 剥离后仍含 %q：%q", bad, got)
		}
	}
	for _, want := range []string{"标题", "正文", "链接", "code", "第一项", "第二项"} {
		if !strings.Contains(got, want) {
			t.Fatalf("markdown 剥离丢了正文 %q：%q", want, got)
		}
	}

	// html 的块级标签之间要有分隔，否则两段会粘成一个词
	html := `<p>段落一</p><p>段落二 &amp; 结尾</p><script>alert(1)</script>`
	got = PlainText(model.ContentFormatHTML, html)
	if strings.Contains(got, "<") || strings.Contains(got, "alert") {
		t.Fatalf("html 剥离后仍含标签或脚本：%q", got)
	}
	if !strings.Contains(got, "段落一 段落二 & 结尾") {
		t.Fatalf("html 剥离结果不对：%q", got)
	}

	// 纯文本原样保留（只压空白），不能被当成标记处理掉
	plain := "a_b * c\n\n第二段"
	if got := PlainText(model.ContentFormatPlain, plain); got != "a_b * c 第二段" {
		t.Fatalf("纯文本不该被改动：%q", got)
	}
}

// TestIngestDefaultsToPlain 老爬虫不传 format 必须还能入库。
func TestIngestDefaultsToPlain(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	res, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("f-1", "纯文本")}})
	if err != nil || res.Accepted != 1 {
		t.Fatalf("推送失败: %v %+v", err, res)
	}
	var a model.NewsArticle
	db.Where("external_id = ?", "f-1").First(&a)
	if a.ContentFormat != model.ContentFormatPlain {
		t.Fatalf("缺省格式应为 plain，实际 %q", a.ContentFormat)
	}
}

// TestIngestRejectsUnknownFormat 格式标错是条目级错误，不能拖垮同批其它条目。
func TestIngestRejectsUnknownFormat(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	bad := extItem("f-2", "格式错误")
	bad.Format = "richtext"
	good := extItem("f-3", "格式正确")
	good.Format = "markdown"

	res, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{bad, good}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Invalid != 1 || res.Accepted != 1 {
		t.Fatalf("应 1 条非法 1 条入库，实际 invalid=%d accepted=%d", res.Invalid, res.Accepted)
	}
	if len(res.Errors) != 1 || res.Errors[0].Index != 0 || !strings.Contains(res.Errors[0].Reason, "正文格式") {
		t.Fatalf("错误明细不对: %+v", res.Errors)
	}
	var n int64
	db.Model(&model.NewsArticle{}).Where("external_id = ?", "f-2").Count(&n)
	if n != 0 {
		t.Fatalf("非法格式不该落库，实际 %d 条", n)
	}
}

// TestIngestMarkdownCountsAndSummary md 的字数与自动摘要必须基于剥离后的文字。
func TestIngestMarkdownCountsAndSummary(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	it := extItem("f-4", "带格式的稿子")
	it.Format = "markdown"
	it.Summary = ""
	it.Content = "## 大标题\n\n这是**正文**，含[链接](https://example.com)。\n"
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}}); err != nil {
		t.Fatal(err)
	}

	var a model.NewsArticle
	db.Where("external_id = ?", "f-4").First(&a)
	if a.ContentFormat != model.ContentFormatMarkdown {
		t.Fatalf("格式未落库: %q", a.ContentFormat)
	}
	if strings.HasPrefix(a.Summary, "#") || strings.Contains(a.Summary, "**") {
		t.Fatalf("摘要应按纯文本截取，实际 %q", a.Summary)
	}
	want := len([]rune(PlainText(model.ContentFormatMarkdown, a.Content)))
	if a.WordCount != want {
		t.Fatalf("字数应按剥离后计算：期望 %d，实际 %d", want, a.WordCount)
	}
	if a.WordCount >= len([]rune(a.Content)) {
		t.Fatalf("字数没有剔除标记：%d >= %d", a.WordCount, len([]rune(a.Content)))
	}
}

// TestIngestFormatChangeIsUpdated 只改格式也算内容变更，否则消费端永远拿不到新格式。
func TestIngestFormatChangeIsUpdated(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	it := extItem("f-5", "同样的字节")
	it.Format = "plain"
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}}); err != nil {
		t.Fatal(err)
	}
	// 文本一字不改，只是改标注：上游从"原样文本"改成"这是 markdown"
	it.Format = "markdown"
	res, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 || res.Duplicate != 0 {
		t.Fatalf("改格式应算更新，实际 updated=%d dup=%d", res.Updated, res.Duplicate)
	}
	var a model.NewsArticle
	db.Where("external_id = ?", "f-5").First(&a)
	if a.ContentFormat != model.ContentFormatMarkdown {
		t.Fatalf("格式未覆盖: %q", a.ContentFormat)
	}
}

// TestUpdateFormatRecounts 管理端改格式后字数与指纹要跟着变。
func TestUpdateFormatRecounts(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	it := extItem("f-6", "运营改格式")
	it.Summary = "手写摘要"
	it.Content = "<p>一段富文本</p>"
	it.Format = "plain" // 上游错标成纯文本，运营在后台改正
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}}); err != nil {
		t.Fatal(err)
	}
	var before model.NewsArticle
	db.Where("external_id = ?", "f-6").First(&before)

	html := "html"
	a, err := svc.Update(ctx, before.ID, UpdateInput{ContentFormat: &html})
	if err != nil {
		t.Fatalf("改格式失败: %v", err)
	}
	if a.ContentFormat != model.ContentFormatHTML {
		t.Fatalf("格式未更新: %q", a.ContentFormat)
	}
	if a.WordCount != len([]rune("一段富文本")) {
		t.Fatalf("字数未按新格式重算: %d", a.WordCount)
	}
	if a.ContentHash == before.ContentHash {
		t.Fatal("格式变了指纹必须变，否则上游重推不会触发覆盖")
	}
	// 运营手写的摘要不能被重算冲掉
	if a.Summary != "手写摘要" {
		t.Fatalf("手写摘要被覆盖: %q", a.Summary)
	}
}

func TestUpdateFormatValidation(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("f-7", "校验")}}); err != nil {
		t.Fatal(err)
	}
	var row model.NewsArticle
	db.Where("external_id = ?", "f-7").First(&row)

	for _, v := range []string{"", "richtext", "md"} {
		bad := v
		if _, err := svc.Update(ctx, row.ID, UpdateInput{ContentFormat: &bad}); err == nil {
			t.Fatalf("格式 %q 应被拒绝", v)
		}
	}

	var after model.NewsArticle
	db.Where("id = ?", row.ID).First(&after)
	if after.ContentFormat != model.ContentFormatPlain {
		t.Fatalf("失败请求不该改库: %q", after.ContentFormat)
	}
}
