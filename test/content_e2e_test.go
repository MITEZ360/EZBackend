package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// issueKey 签发一把开放密钥，返回明文与 ID。
//
// 明文只在创建响应里出现一次，测试里必须立刻拿住——后面所有开放接口调用
// 都靠它，重新查列表是拿不回来的。
func issueKey(t *testing.T, e *env, scopes ...string) (plain, id string) {
	t.Helper()
	code, body := e.jsonCall(http.MethodPost, "/api/v1/api-keys", map[string]any{
		"name": "content-e2e", "kind": "service", "scopes": scopes,
	}, e.authHeaders())
	data := mustOK(t, code, body, "签发密钥")
	key, _ := data["key"].(map[string]any)
	if key == nil || data["plain"] == nil {
		t.Fatalf("签发响应缺少 key/plain: %v", data)
	}
	return data["plain"].(string), key["id"].(string)
}

func keyHeaders(plain string) map[string]string {
	return map[string]string{"X-API-Key": plain}
}

// seedContentMeta 建一个分类与一个来源，返回来源编码。
func seedContentMeta(t *testing.T, e *env, source string) {
	t.Helper()
	auth := e.authHeaders()
	code, body := e.jsonCall(http.MethodPost, "/api/v1/news-categories", map[string]any{
		"code": "tech", "name": "科技",
	}, auth)
	if code != http.StatusOK && code != http.StatusCreated && code != http.StatusConflict {
		t.Fatalf("建分类失败: %d %v", code, body)
	}
	code, body = e.jsonCall(http.MethodPost, "/api/v1/news-sources", map[string]any{
		"code": source, "name": source, "kind": "api",
	}, auth)
	if code != http.StatusOK && code != http.StatusCreated && code != http.StatusConflict {
		t.Fatalf("建来源失败: %d %v", code, body)
	}
}

func contentItem(ext, title string) map[string]any {
	return map[string]any{
		"externalId": ext,
		"title":      title,
		"content":    "正文：" + title,
		"summary":    "摘要：" + title,
		"category":   "tech",
		"tags":       []string{"ai", "chip"},
	}
}

// TestContentFullLifecycle 推送 → 查询 → 订正 → 编辑 → 下架 → 重推 → 上架。
//
// 这条链路覆盖了内容系统全部对外契约，任何一环行为漂移都会在这里暴露。
func TestContentFullLifecycle(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plain)

	// 1. 推送三条。
	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{
			contentItem("a-1", "第一条"), contentItem("a-2", "第二条"), contentItem("a-3", "第三条"),
		},
	}, kh)
	res := mustOK(t, code, body, "首次推送")
	if res["accepted"].(float64) != 3 {
		t.Fatalf("首推应新增 3 条，实际 %v", res)
	}

	// 2. 原样重推：全部算重复，不产生写入。
	code, body = e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{contentItem("a-1", "第一条")},
	}, kh)
	res = mustOK(t, code, body, "重复推送")
	if res["duplicate"].(float64) != 1 || res["accepted"].(float64) != 0 {
		t.Fatalf("重复推送应记为 duplicate，实际 %v", res)
	}

	// 3. 订正标题：必须覆盖，并单独计入 updated。
	code, body = e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{contentItem("a-2", "第二条（已更正）")},
	}, kh)
	res = mustOK(t, code, body, "订正推送")
	if res["updated"].(float64) != 1 {
		t.Fatalf("内容变更应记为 updated，实际 %v", res)
	}

	// 4. 开放查询能看到订正后的标题，客户端拿不到草稿字段。
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=10", nil, kh)
	page := mustOK(t, code, body, "开放查询")
	list, _ := page["list"].([]any)
	if len(list) != 3 {
		t.Fatalf("应查到 3 条，实际 %d", len(list))
	}
	titles := map[string]bool{}
	var targetID string
	for _, it := range list {
		m := it.(map[string]any)
		titles[m["title"].(string)] = true
		if m["title"] == "第二条（已更正）" {
			targetID = m["id"].(string)
		}
	}
	if !titles["第二条（已更正）"] {
		t.Fatalf("订正后的标题没生效，实际 %v", titles)
	}
	if targetID == "" {
		t.Fatal("列表里找不到目标条目")
	}

	// 5. 管理端编辑标题与标签。
	code, body = e.jsonCall(http.MethodPut, "/api/v1/news/"+targetID, map[string]any{
		"title": "人工改过的标题", "tags": []string{"人工"},
	}, e.authHeaders())
	edited := mustOK(t, code, body, "编辑资讯")
	if edited["title"] != "人工改过的标题" {
		t.Fatalf("编辑未生效: %v", edited["title"])
	}
	// 未提交的字段不能被清空——只改标题不该把正文抹掉。
	if edited["content"] != "正文：第二条（已更正）" {
		t.Fatalf("正文被误清: %v", edited["content"])
	}

	// 6. 下架：开放列表少一条，开放详情直接 404。
	code, body = e.jsonCall(http.MethodPut, "/api/v1/news/"+targetID+"/status",
		map[string]any{"status": 0}, e.authHeaders())
	mustOK(t, code, body, "下架")
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=10", nil, kh)
	page = mustOK(t, code, body, "下架后查询")
	if list, _ := page["list"].([]any); len(list) != 2 {
		t.Fatalf("下架后开放列表应剩 2 条，实际 %d", len(list))
	}
	if code, _ = e.callRaw(http.MethodGet, "/api/open/v1/news/"+targetID, nil, kh); code != http.StatusNotFound {
		t.Fatalf("下架条目详情应 404，实际 %d", code)
	}

	// 7. 上游带着新内容重推：正文该更新，但状态必须还是下架。
	code, body = e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{contentItem("a-2", "上游又改了一次")},
	}, kh)
	res = mustOK(t, code, body, "下架后重推")
	if res["updated"].(float64) != 1 {
		t.Fatalf("内容变更应记为 updated，实际 %v", res)
	}
	code, body = e.jsonCall(http.MethodGet, "/api/v1/news/"+targetID, nil, e.authHeaders())
	detail := mustOK(t, code, body, "管理端详情")
	if detail["title"] != "上游又改了一次" {
		t.Fatalf("重推内容未生效: %v", detail["title"])
	}
	if detail["status"].(float64) != 0 {
		t.Fatalf("重推把下架状态覆盖了: status=%v", detail["status"])
	}

	// 8. 重新上架，客户端又能看到。
	code, body = e.jsonCall(http.MethodPut, "/api/v1/news/"+targetID+"/status",
		map[string]any{"status": 1}, e.authHeaders())
	mustOK(t, code, body, "上架")
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=10", nil, kh)
	page = mustOK(t, code, body, "上架后查询")
	if list, _ := page["list"].([]any); len(list) != 3 {
		t.Fatalf("上架后应恢复 3 条，实际 %d", len(list))
	}
}

// requireKeyOnOpenRead 把开放读接口从「默认公开」切成「必须密钥」。
//
// 读接口的代码默认是 public（端侧不登录也能浏览），而 gate 的 public 分支
// 只解析身份、不校验密钥 scope，也不计日配额——这是产品决策，不是缺陷。
// 任何想验证「密钥通道」的断言都必须先显式改档位，顺带把后台热改这条链路
// 也测了；直接假设默认值等于把测试焊在某个版本的默认配置上。
func requireKeyOnOpenRead(t *testing.T, e *env) {
	t.Helper()
	code, body := e.jsonCall(http.MethodPut, "/api/v1/routes/policies", map[string]any{
		"method": http.MethodGet,
		"path":   "/api/open/v1/news",
		"kind":   "api_key",
		"perm":   "news:read",
		"reason": "端侧内容需要按密钥计量配额",
	}, e.authHeaders())
	mustOK(t, code, body, "把开放读接口切成密钥档位")
}

// TestContentKeyScopes 密钥的 scope 必须真正生效。
//
// 写入密钥泄露的后果是内容被污染，读取密钥泄露只是被多看几篇。
// 两者混用等于把前者的风险扩大到所有只读调用方。
func TestContentKeyScopes(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	requireKeyOnOpenRead(t, e)

	readOnly, _ := issueKey(t, e, "news:read")
	writeOnly, _ := issueKey(t, e, "news:ingest")

	// 只读密钥不能推送。
	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{contentItem("s-1", "越权写入")},
	}, keyHeaders(readOnly))
	if code != http.StatusForbidden {
		t.Fatalf("只读密钥推送应 403，实际 %d %v", code, body)
	}

	// 只写密钥不能查询。
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=10", nil, keyHeaders(writeOnly))
	if code != http.StatusForbidden {
		t.Fatalf("只写密钥查询应 403，实际 %d %v", code, body)
	}

	// 没有密钥连门都进不去。
	code, _ = e.callRaw(http.MethodGet, "/api/open/v1/news", nil, nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("无密钥应 401，实际 %d", code)
	}

	// 伪造密钥同样是 401。
	code, _ = e.callRaw(http.MethodGet, "/api/open/v1/news", nil, keyHeaders("tenon_fake_key_value"))
	if code != http.StatusUnauthorized {
		t.Fatalf("伪造密钥应 401，实际 %d", code)
	}
}

// TestContentIngestValidation 单条不合法只影响该条，请求级错误整批拒绝。
func TestContentIngestValidation(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plain)

	// 未配置的来源：整批拒绝——来源是请求级属性，写一半没有意义。
	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "not-exist", "items": []any{contentItem("x-1", "x")},
	}, kh)
	if code != http.StatusForbidden {
		t.Fatalf("未知来源应 403，实际 %d %v", code, body)
	}

	// 空 items：请求级校验失败。
	code, body = e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{},
	}, kh)
	if code != http.StatusBadRequest {
		t.Fatalf("空批次应 400，实际 %d %v", code, body)
	}

	// 条目级问题只计入 invalid，其余条目照常入库。
	longContent := strings.Repeat("正", 200<<10+1)
	code, body = e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{
			contentItem("v-ok", "合法条目"),
			map[string]any{"externalId": "v-notitle", "category": "tech"},                // 无标题
			map[string]any{"externalId": "v-nocat", "title": "无分类", "content": "x"},      // 无分类
			map[string]any{"externalId": "v-badcat", "title": "坏分类", "category": "nope"}, // 分类不在白名单
			map[string]any{"externalId": "v-huge", "title": "超长", "category": "tech", "content": longContent},
		},
	}, kh)
	res := mustOK(t, code, body, "混合批次")
	if res["accepted"].(float64) != 1 {
		t.Fatalf("只有 1 条合法，实际 accepted=%v", res["accepted"])
	}
	if res["invalid"].(float64) != 4 {
		t.Fatalf("应有 4 条 invalid，实际 %v（%v）", res["invalid"], res["errors"])
	}

	// 同一个来源下，不同来源的 externalId 互不冲突。
	seedContentMeta(t, e, "other")
	code, body = e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "other", "items": []any{contentItem("v-ok", "另一个源的同名条目")},
	}, kh)
	res = mustOK(t, code, body, "跨来源推送")
	if res["accepted"].(float64) != 1 {
		t.Fatalf("跨来源同 externalId 应各自入库，实际 %v", res)
	}
}

// TestContentCursorPaging 游标分页不重不漏，且 limit 被夹到合理区间。
func TestContentCursorPaging(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plain)

	items := make([]any, 0, 30)
	for i := 0; i < 30; i++ {
		items = append(items, contentItem(fmt.Sprintf("p-%02d", i), fmt.Sprintf("第 %02d 条", i)))
	}
	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch",
		map[string]any{"source": "wire", "items": items}, kh)
	if res := mustOK(t, code, body, "批量推送"); res["accepted"].(float64) != 30 {
		t.Fatalf("应入库 30 条，实际 %v", res["accepted"])
	}

	seen := map[string]int{}
	cursor := ""
	for round := 0; round < 10; round++ {
		path := "/api/open/v1/news?limit=10"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		code, body := e.jsonCall(http.MethodGet, path, nil, kh)
		page := mustOK(t, code, body, "翻页")
		list, _ := page["list"].([]any)
		for _, it := range list {
			id := it.(map[string]any)["id"].(string)
			seen[id]++
		}
		more, _ := page["hasMore"].(bool)
		if !more {
			break
		}
		cursor, _ = page["nextCursor"].(string)
		if cursor == "" {
			t.Fatal("hasMore 为真但没给游标")
		}
	}
	if len(seen) != 30 {
		t.Fatalf("翻完应见到 30 条，实际 %d", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("条目 %s 出现 %d 次，游标分页重复了", id, n)
		}
	}

	// 非法游标明确报 400，而不是静默从第一页重来——
	// 那样调用方会拿到重复数据却以为自己还在往后翻。
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?cursor=not-base64&limit=5", nil, kh)
	if code != http.StatusBadRequest {
		t.Fatalf("非法游标应 400，实际 %d %v", code, body)
	}

	// 超大 limit 被夹到 100，负数为 0 也按默认值处理。
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=10000", nil, kh)
	if code != http.StatusOK {
		t.Fatalf("超大 limit 应被夹住，实际 %d", code)
	}
	if list, _ := mustOK(t, code, body, "超大 limit")["list"].([]any); len(list) > 100 {
		t.Fatalf("limit 未夹到 100，返回 %d 条", len(list))
	}
	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=-5", nil, kh)
	if code != http.StatusOK {
		t.Fatalf("负数 limit 应按默认值处理，实际 %d %v", code, body)
	}
}

// TestContentConcurrentIngest 并发重推同一批数据只应产生一份。
//
// 爬虫多实例同时跑、或者网络重试叠加重试，都会出现这种场景。
// 如果去重靠"先查再插"，并发下两边都查不到就会插两条。
func TestContentConcurrentIngest(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plain)

	const workers = 20
	payload := map[string]any{
		"source": "wire",
		"items":  []any{contentItem("c-1", "并发条目"), contentItem("c-2", "并发条目二")},
	}
	var wg sync.WaitGroup
	codes := make([]int, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			code, _ := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", payload, kh)
			codes[idx] = code
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Fatalf("第 %d 个并发推送失败: %d", i, c)
		}
	}

	code, body := e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=50", nil, kh)
	page := mustOK(t, code, body, "并发后查询")
	if list, _ := page["list"].([]any); len(list) != 2 {
		t.Fatalf("并发重推后应恰好 2 条，实际 %d", len(list))
	}
}

// TestContentRetentionWindow 早于保留窗口的数据被拒收，不占存储也不误导上游。
func TestContentRetentionWindow(t *testing.T) {
	e := newEnv(t)
	e.mustLogin("admin", "Admin@123456")
	seedContentMeta(t, e, "wire")
	plain, _ := issueKey(t, e, "news:ingest", "news:read")
	kh := keyHeaders(plain)

	old := contentItem("r-old", "很久以前")
	old["publishedAt"] = "2020-01-01T00:00:00Z"
	future := contentItem("r-future", "来自未来")
	future["publishedAt"] = "2099-01-01T00:00:00Z"

	code, body := e.jsonCall(http.MethodPost, "/api/open/v1/news/batch", map[string]any{
		"source": "wire", "items": []any{old, future},
	}, kh)
	res := mustOK(t, code, body, "窗口外推送")
	if res["expired"].(float64) != 1 {
		t.Fatalf("过期条目应计 expired，实际 %v", res)
	}
	if res["accepted"].(float64) != 1 {
		t.Fatalf("未来时间应被纠正后入库，实际 %v", res)
	}

	code, body = e.jsonCall(http.MethodGet, "/api/open/v1/news?limit=10", nil, kh)
	list, _ := mustOK(t, code, body, "查询")["list"].([]any)
	if len(list) != 1 {
		t.Fatalf("窗口外数据不该入库，实际 %d 条", len(list))
	}
}
