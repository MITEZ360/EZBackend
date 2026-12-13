package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// issueKeyWith 签发密钥并允许附加字段（配额、限流、IP 白名单）。
func issueKeyWith(t *testing.T, e *env, payload map[string]any) string {
	t.Helper()
	if _, ok := payload["name"]; !ok {
		payload["name"] = "content-edge"
	}
	if _, ok := payload["kind"]; !ok {
		payload["kind"] = "service"
	}
	code, body := e.jsonCall(http.MethodPost, "/api/v1/api-keys", payload, e.authHeaders())
	data := mustOK(t, code, body, "签发密钥")
	plain, _ := data["plain"].(string)
	if plain == "" {
		t.Fatalf("签发响应缺少 plain: %v", data)
	}
	return plain
}

// openByExt 拉一页开放列表，按 externalId 建索引。
func openByExt(t *testing.T, e *env, plain string) map[string]map[string]any {
	t.Helper()
	code, body := e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=100", nil, keyHeaders(plain))
	page := mustOK(t, code, body, "开放列表")
	list, _ := page["list"].([]any)
	out := make(map[string]map[string]any, len(list))
	for _, it := range list {
		m := it.(map[string]any)
		if ext, ok := m["externalId"].(string); ok {
			out[ext] = m
		}
	}
	return out
}

// TestContentBatchBoundary 单批 200 条是硬上限，第 201 条必须被拒绝。
//
// 上限存在的意义是保护单次事务的时长与内存，不是"建议不要超过"。
// 如果超了只是悄悄截断，爬虫会以为全都推成功了。
func TestContentBatchBoundary(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plain)

	mk := func(n int) []any {
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, contentItem(fmt.Sprintf("b-%03d", i), fmt.Sprintf("批量第 %d 条", i)))
		}
		return out
	}

	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch",
		map[string]any{"source": "wire", "items": mk(200)}, kh)
	if res := mustOK(t, code, body, "200 条"); res["accepted"].(float64) != 200 {
		t.Fatalf("200 条应全部入库，实际 %v", res["accepted"])
	}

	code, body = e.jsonCall(http.MethodPost, "/api/open/v1/news/batch",
		map[string]any{"source": "wire", "items": mk(201)}, kh)
	if code != http.StatusBadRequest {
		t.Fatalf("201 条应被拒绝，实际 %d %v", code, body)
	}
}

// TestContentFieldBoundary 推送路径的容错边界。
//
// 与编辑路径的差别：爬虫给的脏数据不能拖垮整批，所以截断与丢弃；
// 人手在后台填的则一律拒绝，不能悄悄改他的输入。
func TestContentFieldBoundary(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plain)

	title300 := strings.Repeat("标", 300)
	title301 := strings.Repeat("标", 301)
	tags := make([]string, 0, 15)
	for i := 0; i < 15; i++ {
		tags = append(tags, fmt.Sprintf("tag-%02d", i))
	}
	longTag := strings.Repeat("长", 40)

	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{
			map[string]any{"externalId": "f-300", "title": title300, "category": "tech"},
			map[string]any{"externalId": "f-301", "title": title301, "category": "tech"},
			map[string]any{"externalId": "f-tags", "title": "标签超限", "category": "tech", "tags": tags},
			map[string]any{"externalId": "f-longtag", "title": "超长标签", "category": "tech",
				"tags": []string{longTag, "ok"}},
		},
	}, kh)
	res := mustOK(t, code, body, "边界推送")
	if res["accepted"].(float64) != 4 {
		t.Fatalf("四条都应入库，实际 %v（%v）", res, res["errors"])
	}

	byExt := openByExt(t, e, plain)
	if n := len([]rune(byExt["f-300"]["title"].(string))); n != 300 {
		t.Fatalf("300 字标题应原样保留，实际 %d 字", n)
	}
	// 301 字被截断到 300，而不是整条丢弃——爬虫不该因为标题多一个字就丢数据。
	if n := len([]rune(byExt["f-301"]["title"].(string))); n != 300 {
		t.Fatalf("301 字标题应截断到 300，实际 %d 字", n)
	}
	if got, _ := byExt["f-tags"]["tags"].([]any); len(got) != 12 {
		t.Fatalf("标签上限 12，实际 %d 个", len(got))
	}
	// 单个超长标签被丢弃，合法的那个保留。
	got, _ := byExt["f-longtag"]["tags"].([]any)
	if len(got) != 1 || got[0] != "ok" {
		t.Fatalf("超长标签应被丢弃，实际 %v", got)
	}
}

// TestContentKeywordEscaping 关键词里的 % 与 _ 必须按字面量匹配。
//
// 不转义的话 LIKE '100%' 会命中所有以 100 开头的标题，
// 搜索框一输入百分号就把整库捞出来，看起来像"搜索没生效"。
func TestContentKeywordEscaping(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plain)

	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{
			contentItem("k-1", "100%纯棉"),
			contentItem("k-2", "100元优惠"),
			contentItem("k-3", "abc_def 命名"),
			contentItem("k-4", "abcXdef 命名"),
		},
	}, kh)
	mustOK(t, code, body, "推送")

	countOf := func(keyword string) int {
		t.Helper()
		code, body := e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=50&keyword="+keyword, nil, kh)
		page := mustOK(t, code, body, "关键词查询 "+keyword)
		list, _ := page["list"].([]any)
		return len(list)
	}
	// 百分号按字面量：只应命中 "100%纯棉"。
	if n := countOf("100%25"); n != 1 {
		t.Fatalf("关键词 100%% 应命中 1 条，实际 %d", n)
	}
	// 下划线同理：只命中 abc_def，不应命中 abcXdef。
	if n := countOf("abc_def"); n != 1 {
		t.Fatalf("关键词 abc_def 应命中 1 条，实际 %d", n)
	}
	if n := countOf("abc"); n != 2 {
		t.Fatalf("关键词 abc 应命中 2 条，实际 %d", n)
	}
}

// TestContentOversizedBody 超出 max_body_size 的推送必须明确报 413。
//
// 报 400「参数格式错误」会让上游去改 JSON 结构，改一百遍也没用。
func TestContentOversizedBody(t *testing.T) {
	e := newEnvWithServer(t, "  max_body_size: 4096")
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest")
	kh := keyHeaders(plain)

	big := strings.Repeat("a", 4096)
	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{
			map[string]any{"externalId": "o-1", "title": "超大", "category": "tech", "content": big},
		},
	}, kh)
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限请求体应 413，实际 %d %v", code, body)
	}
	// 小载荷仍应正常，边界不能误伤。
	code, body = e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{contentItem("o-2", "小载荷")},
	}, kh)
	if code != http.StatusOK {
		t.Fatalf("正常载荷应成功，实际 %d %v", code, body)
	}
}

// TestContentDailyQuota 密钥的每日配额用尽后必须 429。
//
// 配额是运营给调用方划的成本线，形同虚设比不设更危险——
// 对方按"没被限"来规划流量，等真出问题才发现没有刹车。
func TestContentDailyQuota(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	// 配额只在密钥通道上生效：读接口默认公开，公开档位不解析密钥，自然
	// 也不记账。先切档位再谈配额，否则测的是一个不存在的通道。
	requireKeyOnOpenRead(t, e)
	plain := issueKeyWith(t, e, map[string]any{
		"scopes": []string{"news:read"}, "dailyQuota": 2,
	})
	kh := keyHeaders(plain)

	var codes []int
	for i := 0; i < 4; i++ {
		code, _ := e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=1", nil, kh)
		codes = append(codes, code)
	}
	if codes[0] != http.StatusOK || codes[1] != http.StatusOK {
		t.Fatalf("配额内的前两次应成功，实际 %v", codes)
	}
	for _, c := range codes[2:] {
		if c != http.StatusTooManyRequests {
			t.Fatalf("超出配额应 429，实际 %v", codes)
		}
	}
}

// TestContentAdminPagingDeep 管理端深分页不重不漏。
//
// 列表默认按发布时间倒序，同一秒入库的一批数据排序键完全相同，
// 只有加了 id 作为次级排序才稳定，否则翻页会出现重复与漏项。
func TestContentAdminPagingDeep(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")

	items := make([]any, 0, 60)
	for i := 0; i < 60; i++ {
		items = append(items, contentItem(fmt.Sprintf("d-%02d", i), fmt.Sprintf("深翻页 %02d", i)))
	}
	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch",
		map[string]any{"source": "wire", "items": items}, keyHeaders(plain))
	if res := mustOK(t, code, body, "批量推送"); res["accepted"].(float64) != 60 {
		t.Fatalf("应入库 60 条，实际 %v", res["accepted"])
	}

	seen := map[string]int{}
	for page := 1; page <= 4; page++ {
		code, body := e.jsonCall(http.MethodGet,
			fmt.Sprintf("/api/v1/news?page=%d&page_size=20", page), nil, e.authHeaders())
		data := mustOK(t, code, body, "管理端翻页")
		list, _ := data["list"].([]any)
		for _, it := range list {
			seen[it.(map[string]any)["id"].(string)]++
		}
	}
	if len(seen) != 60 {
		t.Fatalf("四页合计应覆盖 60 条，实际 %d", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("条目 %s 出现 %d 次，深分页排序不稳定", id, n)
		}
	}
}
