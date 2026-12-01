package news

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MITEZ360/tenon/internal/model"
)

// extItem 构造一条带稳定外部 ID 的推送，便于验证覆盖语义。
func extItem(ext, title string) IngestItem {
	now := time.Now().UTC()
	return IngestItem{
		ExternalID: ext, Title: title,
		Summary: "摘要：" + title, Content: "正文内容：" + title,
		Category: "tech", PublishedAt: &now,
	}
}

// TestIngestOverwritesChangedContent 上游更正标题后必须覆盖，而不是当作重复丢弃。
//
// 这是推送型内容系统最容易踩的坑：用"外部 ID 已存在"判重，看起来幂等，
// 实际上把上游所有更正都挡在门外，运营在后台看到的永远是第一版。
func TestIngestOverwritesChangedContent(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	first, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("a-1", "旧标题")}})
	if err != nil {
		t.Fatalf("首次推送失败: %v", err)
	}
	if first.Accepted != 1 || first.Updated != 0 {
		t.Fatalf("首次应新增 1 条，实际 accepted=%d updated=%d", first.Accepted, first.Updated)
	}

	var before model.NewsArticle
	if err := db.Where("external_id = ?", "a-1").First(&before).Error; err != nil {
		t.Fatal(err)
	}

	second, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("a-1", "更正后的标题")}})
	if err != nil {
		t.Fatalf("二次推送失败: %v", err)
	}
	if second.Updated != 1 || second.Accepted != 0 || second.Duplicate != 0 {
		t.Fatalf("内容变化应记为更新 1 条，实际 accepted=%d updated=%d dup=%d",
			second.Accepted, second.Updated, second.Duplicate)
	}

	var after model.NewsArticle
	if err := db.Where("external_id = ?", "a-1").First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.Title != "更正后的标题" {
		t.Fatalf("标题未覆盖，实际 %q", after.Title)
	}
	// 主键与首次入库时间必须保持不变，否则外部引用的链接会失效、
	// 「入库时间」也不再是真实时间。
	if after.ID != before.ID {
		t.Fatalf("覆盖不该换主键: %s -> %s", before.ID, after.ID)
	}
	if !after.IngestedAt.Equal(before.IngestedAt) {
		t.Fatalf("覆盖不该改入库时间: %s -> %s", before.IngestedAt, after.IngestedAt)
	}
	// 全文只有一条，不能变成两条。
	var count int64
	db.Model(&model.NewsArticle{}).Where("external_id = ?", "a-1").Count(&count)
	if count != 1 {
		t.Fatalf("同一外部 ID 应只有一条，实际 %d", count)
	}
}

// TestIngestUnchangedIsDuplicate 内容一模一样时算重复，不产生写操作。
func TestIngestUnchangedIsDuplicate(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	it := extItem("b-1", "同一条")

	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}}); err != nil {
		t.Fatal(err)
	}
	var before model.NewsArticle
	db.Where("external_id = ?", "b-1").First(&before)

	res, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Duplicate != 1 || res.Updated != 0 || res.Accepted != 0 {
		t.Fatalf("重复推送应记为 duplicate，实际 accepted=%d updated=%d dup=%d",
			res.Accepted, res.Updated, res.Duplicate)
	}
	var after model.NewsArticle
	db.Where("external_id = ?", "b-1").First(&after)
	if !after.PublishedAt.Equal(before.PublishedAt) {
		t.Fatal("重复推送不该改动任何字段")
	}
}

// TestIngestDoesNotResurrectOffline 运营下架的内容不能被上游重推自动上架。
//
// 下架是运营的决定，不是数据的属性。如果覆盖逻辑把 status 一起写回去，
// 违规内容下架后只要爬虫再跑一轮就会重新出现在客户端，且没有任何痕迹。
func TestIngestDoesNotResurrectOffline(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("c-1", "原始标题")}}); err != nil {
		t.Fatal(err)
	}
	var row model.NewsArticle
	db.Where("external_id = ?", "c-1").First(&row)
	if _, err := svc.SetStatus(ctx, row.ID, model.StatusDisabled); err != nil {
		t.Fatalf("下架失败: %v", err)
	}

	// 上游带着新标题重推：内容该更新，但状态必须保持下架。
	res, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("c-1", "更新后的标题")}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 {
		t.Fatalf("内容变化应记为更新，实际 updated=%d", res.Updated)
	}
	var after model.NewsArticle
	db.Where("external_id = ?", "c-1").First(&after)
	if after.Status != model.StatusDisabled {
		t.Fatalf("下架状态被重推覆盖: status=%d", after.Status)
	}
	if after.Title != "更新后的标题" {
		t.Fatalf("内容仍应更新，实际 %q", after.Title)
	}
}

// TestIngestMixedBatch 一批里同时含新增、更正、重复时，三类计数各自准确。
func TestIngestMixedBatch(t *testing.T) {
	svc, _ := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{
		extItem("m-1", "保持"), extItem("m-2", "待更正"),
	}}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{
		extItem("m-1", "保持"),  // 重复
		extItem("m-2", "已更正"), // 更新
		extItem("m-3", "全新"),  // 新增
		extItem("m-3", "全新"),  // 批内重复
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 1 || res.Updated != 1 || res.Duplicate != 2 {
		t.Fatalf("计数不符: accepted=%d updated=%d dup=%d（期望 1/1/2）",
			res.Accepted, res.Updated, res.Duplicate)
	}
	if res.Received != 4 {
		t.Fatalf("received 应为 4，实际 %d", res.Received)
	}
}

// TestUpdatePartialFields 只提交标题时，正文与摘要保持原样。
func TestUpdatePartialFields(t *testing.T) {
	svc, _ := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("u-1", "原标题")}}); err != nil {
		t.Fatal(err)
	}
	var row model.NewsArticle
	svc.db.Where("external_id = ?", "u-1").First(&row)

	title := "新标题"
	got, err := svc.Update(ctx, row.ID, UpdateInput{Title: &title})
	if err != nil {
		t.Fatalf("编辑失败: %v", err)
	}
	if got.Title != "新标题" {
		t.Fatalf("标题未更新: %q", got.Title)
	}
	if got.Content != row.Content || got.Summary != row.Summary {
		t.Fatalf("未提交的字段被改动: content=%q summary=%q", got.Content, got.Summary)
	}
	if got.ContentHash == row.ContentHash {
		t.Fatal("标题变了，内容指纹应随之变化")
	}
}

// TestUpdateAutoSummaryFollowsContent 自动摘要跟着正文变，手写摘要不被动。
func TestUpdateAutoSummaryFollowsContent(t *testing.T) {
	svc, _ := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	// 自动摘要：推送时没给摘要，由正文前 120 字生成。
	it := IngestItem{ExternalID: "s-1", Title: "自动摘要", Content: "第一版正文", Category: "tech"}
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}}); err != nil {
		t.Fatal(err)
	}
	var row model.NewsArticle
	svc.db.Where("external_id = ?", "s-1").First(&row)
	if row.Summary != "第一版正文" {
		t.Fatalf("基线摘要不符: %q", row.Summary)
	}

	content := "第二版正文，内容变了"
	got, err := svc.Update(ctx, row.ID, UpdateInput{Content: &content})
	if err != nil {
		t.Fatal(err)
	}
	if got.Summary != content {
		t.Fatalf("自动摘要应跟随正文，实际 %q", got.Summary)
	}

	// 手写摘要：运营显式改过之后，再改正文不该覆盖它。
	manual := "运营手写的摘要"
	if _, err := svc.Update(ctx, row.ID, UpdateInput{Summary: &manual}); err != nil {
		t.Fatal(err)
	}
	content2 := "第三版正文"
	got, err = svc.Update(ctx, row.ID, UpdateInput{Content: &content2})
	if err != nil {
		t.Fatal(err)
	}
	if got.Summary != manual {
		t.Fatalf("手写摘要被正文更新覆盖: %q", got.Summary)
	}
}

// TestUpdateValidation 编辑路径对人手输入一律拒绝，不做静默修正。
func TestUpdateValidation(t *testing.T) {
	svc, _ := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("v-1", "标题")}}); err != nil {
		t.Fatal(err)
	}
	var row model.NewsArticle
	svc.db.Where("external_id = ?", "v-1").First(&row)

	blank := "   "
	long := strings.Repeat("很", 301)
	huge := strings.Repeat("a", MaxContent+1)
	badCat := "not-exist"
	future := time.Now().UTC().Add(48 * time.Hour)

	cases := []struct {
		name string
		in   UpdateInput
	}{
		{"空标题", UpdateInput{Title: &blank}},
		{"标题超长", UpdateInput{Title: &long}},
		{"正文超限", UpdateInput{Content: &huge}},
		{"分类不在白名单", UpdateInput{Category: &badCat}},
		{"发布时间太远", UpdateInput{PublishedAt: &future}},
	}
	for _, c := range cases {
		if _, err := svc.Update(ctx, row.ID, c.in); err == nil {
			t.Fatalf("%s 应被拒绝", c.name)
		}
	}

	// 不存在的 ID 应当是 NotFound，而不是悄悄成功。
	title := "x"
	if _, err := svc.Update(ctx, "no-such-id", UpdateInput{Title: &title}); err == nil {
		t.Fatal("不存在的资讯编辑应报错")
	}
}

// TestUpdateClearsTags 空数组表示清空标签，nil 表示不动。
func TestUpdateClearsTags(t *testing.T) {
	svc, _ := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	it := extItem("t-1", "带标签")
	it.Tags = []string{"ai", "chip"}
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}}); err != nil {
		t.Fatal(err)
	}
	var row model.NewsArticle
	svc.db.Where("external_id = ?", "t-1").First(&row)
	if len(row.Tags) != 2 {
		t.Fatalf("基线标签数不符: %v", row.Tags)
	}

	got, err := svc.Update(ctx, row.ID, UpdateInput{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tags) != 2 {
		t.Fatalf("未提交标签不该被清空: %v", got.Tags)
	}

	got, err = svc.Update(ctx, row.ID, UpdateInput{Tags: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tags) != 0 {
		t.Fatalf("空数组应清空标签: %v", got.Tags)
	}
}

// TestSetStatus 上下架与非法状态。
func TestSetStatus(t *testing.T) {
	svc, _ := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("st-1", "状态")}}); err != nil {
		t.Fatal(err)
	}
	var row model.NewsArticle
	svc.db.Where("external_id = ?", "st-1").First(&row)

	got, err := svc.SetStatus(ctx, row.ID, model.StatusDisabled)
	if err != nil {
		t.Fatalf("下架失败: %v", err)
	}
	if got.Status != model.StatusDisabled {
		t.Fatalf("状态未生效: %d", got.Status)
	}
	// 重复下架不是错误——运维连点两次不该报错。
	if _, err := svc.SetStatus(ctx, row.ID, model.StatusDisabled); err != nil {
		t.Fatalf("重复下架应幂等: %v", err)
	}
	got, err = svc.SetStatus(ctx, row.ID, model.StatusEnabled)
	if err != nil || got.Status != model.StatusEnabled {
		t.Fatalf("上架失败: %v %d", err, got.Status)
	}

	if _, err := svc.SetStatus(ctx, row.ID, 2); err == nil {
		t.Fatal("非法状态应被拒绝")
	}
	if _, err := svc.SetStatus(ctx, "no-such-id", model.StatusDisabled); err == nil {
		t.Fatal("不存在的资讯应报错")
	}
}

// TestOfflineHiddenFromOpenList 下架后开放接口立刻查不到。
func TestOfflineHiddenFromOpenList(t *testing.T) {
	svc, _ := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{extItem("h-1", "会下架的")}}); err != nil {
		t.Fatal(err)
	}
	var row model.NewsArticle
	svc.db.Where("external_id = ?", "h-1").First(&row)

	page, err := svc.CursorList(ctx, CursorQuery{Limit: 10})
	if err != nil || len(page.List) != 1 {
		t.Fatalf("下架前应能查到: %v len=%d", err, len(page.List))
	}
	if _, err := svc.SetStatus(ctx, row.ID, model.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	page, err = svc.CursorList(ctx, CursorQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.List) != 0 {
		t.Fatalf("下架后不该出现在开放列表，实际 %d 条", len(page.List))
	}
}

// TestIngestUpdatePreservesTags 带标签的条目被订正时，标签也要跟着更新。
//
// tags 是 serializer:json 字段，走 map 更新会绕过序列化器直接报错——
// 这条用例专门守住"批量更新必须走 struct + Select"这个实现选择。
func TestIngestUpdatePreservesTags(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()

	first := extItem("g-1", "带标签的条目")
	first.Tags = []string{"旧标签"}
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{first}}); err != nil {
		t.Fatal(err)
	}

	second := extItem("g-1", "带标签的条目（订正）")
	second.Tags = []string{"新标签", "另一个"}
	res, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{second}})
	if err != nil {
		t.Fatalf("带标签的订正应成功: %v", err)
	}
	if res.Updated != 1 {
		t.Fatalf("应记为更新，实际 %+v", res)
	}
	var row model.NewsArticle
	db.Where("external_id = ?", "g-1").First(&row)
	// cleanTags 会排序，所以按集合判断而不是按下标。
	got := map[string]bool{}
	for _, tag := range row.Tags {
		got[tag] = true
	}
	if len(got) != 2 || !got["新标签"] || !got["另一个"] {
		t.Fatalf("标签未更新: %v", row.Tags)
	}
	if got["旧标签"] {
		t.Fatalf("旧标签应被替换掉: %v", row.Tags)
	}
}
