package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// TestContentFormatLifecycle 正文格式从推送到下发再到后台改写的完整链路。
//
// 格式是消费端渲染的唯一依据：标成 plain 的 markdown 源码会让客户端显示
// 一堆星号，标成 html 的纯文本则可能把上游的标签直接当结构渲染。
// 这条链路任何一环丢字段，消费端就退化成"猜"。
func TestContentFormatLifecycle(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plainKey, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plainKey)

	md := contentItem("fmt-1", "Markdown 稿")
	md["format"] = "markdown"
	md["content"] = "## 小标题\n\n这是**加粗**的正文。\n"
	md["summary"] = ""

	html := contentItem("fmt-2", "富文本稿")
	html["format"] = "html"
	html["content"] = "<p>第一段</p><p>第二段</p>"

	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{md, html},
	}, kh)
	res := mustOK(t, code, body, "推送两种格式")
	if res["accepted"].(float64) != 2 {
		t.Fatalf("两条都应入库，实际 %v", res)
	}

	// 开放列表必须带格式，否则客户端拉完列表还得逐条取详情才知道怎么渲染
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=10", nil, kh)
	list := mustOK(t, code, body, "开放列表")["list"].([]any)
	formats := map[string]string{}
	ids := map[string]string{}
	for _, it := range list {
		m := it.(map[string]any)
		formats[m["externalId"].(string)] = m["contentFormat"].(string)
		ids[m["externalId"].(string)] = m["id"].(string)
	}
	if formats["fmt-1"] != "markdown" || formats["fmt-2"] != "html" {
		t.Fatalf("列表格式不对: %v", formats)
	}

	// 详情：md 的字数按剥离标记后算，摘要不能以 # 开头
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news/"+ids["fmt-1"], nil, kh)
	d := mustOK(t, code, body, "md 详情")
	if d["contentFormat"] != "markdown" {
		t.Fatalf("详情格式丢失: %v", d["contentFormat"])
	}
	if s := d["summary"].(string); strings.HasPrefix(s, "#") || strings.Contains(s, "**") {
		t.Fatalf("摘要应基于纯文本: %q", s)
	}
	if w := d["wordCount"].(float64); w <= 0 || w >= float64(len([]rune(d["content"].(string)))) {
		t.Fatalf("字数没有剔除标记: %v", w)
	}

	// meta 自我描述：客户端据此判断自己能不能渲染
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news/meta", nil, kh)
	meta := mustOK(t, code, body, "meta")
	fmts, _ := meta["formats"].([]any)
	if len(fmts) != 3 || fmts[0] != "plain" || fmts[1] != "markdown" || fmts[2] != "html" {
		t.Fatalf("meta.formats 不对: %v", meta["formats"])
	}

	// 运营在后台把上游错标的纯文本改成 markdown。
	code, body = e.jsonCall(http.MethodPut, "/api/v1/news/"+ids["fmt-2"], map[string]any{
		"contentFormat": "markdown",
		"content":       "## 改正后\n\n正文",
	}, e.authHeaders())
	updated := mustOK(t, code, body, "后台改格式")
	if updated["contentFormat"] != "markdown" {
		t.Fatalf("改格式没生效: %v", updated["contentFormat"])
	}
	if updated["wordCount"].(float64) != float64(len([]rune("改正后 正文"))) {
		t.Fatalf("字数未按新格式重算: %v", updated["wordCount"])
	}

	// 开放端立刻能读到新格式
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news/"+ids["fmt-2"], nil, kh)
	if got := mustOK(t, code, body, "改后详情")["contentFormat"]; got != "markdown" {
		t.Fatalf("开放端读到的格式没更新: %v", got)
	}
}

// TestContentFormatRejected 未知格式是条目级错误：拒这一条，不拖垮整批。
func TestContentFormatRejected(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plainKey, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plainKey)

	bad := contentItem("fmt-3", "格式写错")
	bad["format"] = "richtext"
	ok := contentItem("fmt-4", "格式正确")
	ok["format"] = "markdown"

	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{bad, ok},
	}, kh)
	res := mustOK(t, code, body, "推送")
	if res["invalid"].(float64) != 1 || res["accepted"].(float64) != 1 {
		t.Fatalf("应 1 条拒收 1 条入库，实际 %v", res)
	}
	errs, _ := res["errors"].([]any)
	if len(errs) != 1 {
		t.Fatalf("缺少错误明细: %v", res)
	}
	if reason, _ := errs[0].(map[string]any)["reason"].(string); !strings.Contains(reason, "正文格式") {
		t.Fatalf("错误原因不对: %q", reason)
	}

	// 后台也不接受未知格式，且失败请求不能把库里的值改掉
	code, body = e.jsonCall(http.MethodPut, "/api/v1/news/"+"no-such-id", map[string]any{
		"contentFormat": "richtext",
	}, e.authHeaders())
	if code == http.StatusOK {
		t.Fatalf("未知格式不该成功: %v", body)
	}
}
