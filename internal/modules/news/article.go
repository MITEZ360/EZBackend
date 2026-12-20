package news

import (
	"context"
	"errors"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
	"gorm.io/gorm"
	"strings"
	"time"
)

// List 管理端分页。不返回正文，避免单页响应过大。
func (s *Service) List(ctx context.Context, p *query.Params, opt ListOptions) ([]*model.NewsArticle, int64, error) {
	db := p.Filter(s.db.WithContext(ctx).Model(&model.NewsArticle{}), map[string]string{
		"category": "category", "source_id": "source_id", "status": "status",
		"published_at": "published_at",
	})
	db = query.Search(db, p.Keyword, "title", "summary", "author")
	db = s.applyWindow(db, opt)

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*model.NewsArticle
	err := db.Omit("content").
		Order(p.Order(map[string]string{
			"published_at": "published_at", "created_at": "published_at",
		}, "published_at DESC, id DESC")).
		Offset(p.Offset()).Limit(p.PageSize).Find(&list).Error
	return list, total, err
}

// CursorList 客户端读接口。只返回已发布条目与列表字段。
func (s *Service) CursorList(ctx context.Context, q CursorQuery) (*CursorPage, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	db := s.db.WithContext(ctx).Model(&model.NewsArticle{}).Where("status = ?", model.StatusEnabled)
	if q.Category != "" {
		db = db.Where("category = ?", strings.ToLower(q.Category))
	}
	if q.Source != "" {
		db = db.Where("source_code = ?", strings.ToLower(q.Source))
	}
	if q.Keyword != "" {
		kw := "%" + escapeLike(strings.TrimSpace(q.Keyword)) + "%"
		db = db.Where("(title LIKE ? ESCAPE '!' OR summary LIKE ? ESCAPE '!')", kw, kw)
	}
	if q.From != nil {
		db = db.Where("published_at >= ?", *q.From)
	}
	if q.To != nil {
		db = db.Where("published_at <= ?", *q.To)
	}
	// 强制保留窗口，即使清理任务延迟也不会读出过期数据
	db = db.Where("published_at >= ?", time.Now().UTC().Add(-s.retention))
	if q.Cursor != "" {
		at, id, err := decodeCursor(q.Cursor)
		if err != nil {
			return nil, errs.BadRequest("游标无效")
		}
		db = db.Where("(published_at < ? OR (published_at = ? AND id < ?))", at, at, id)
	}

	var list []*model.NewsArticle
	if err := db.Omit("content").Order("published_at DESC, id DESC").
		Limit(limit + 1).Find(&list).Error; err != nil {
		return nil, err
	}
	page := &CursorPage{HasMore: len(list) > limit}
	if page.HasMore {
		list = list[:limit]
	}
	page.List = list
	if len(list) == 0 {
		page.List = []*model.NewsArticle{}
	}
	if page.HasMore {
		last := list[len(list)-1]
		page.NextCursor = encodeCursor(last.PublishedAt, last.ID)
	}
	return page, nil
}

// Get 详情。view 为 true 时累加阅读量（异步，不阻塞响应）。
func (s *Service) Get(ctx context.Context, id string, view bool) (*model.NewsArticle, error) {
	var a model.NewsArticle
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&a).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errs.NotFound("资讯不存在或已过期")
		}
		return nil, err
	}
	if view {
		go func() {
			_ = s.db.Model(&model.NewsArticle{}).Where("id = ?", id).
				UpdateColumn("view_count", gorm.Expr("view_count + 1")).Error
		}()
	}
	return &a, nil
}

// Delete 删除单条资讯。
func (s *Service) Delete(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&model.NewsArticle{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("资讯不存在")
	}
	return nil
}

// GetPublished 开放接口取详情：只返回已上架条目。
//
// 下架不等于删除，但对外必须表现成不存在——否则运营下架一篇违规内容后，
// 手里有链接的人仍然能读到全文，下架就只是把列表里的入口藏起来了。
func (s *Service) GetPublished(ctx context.Context, id string) (*model.NewsArticle, error) {
	a, err := s.Get(ctx, id, false)
	if err != nil {
		return nil, err
	}
	if a.Status != model.StatusEnabled {
		return nil, errs.NotFound("资讯不存在或已过期")
	}
	// 阅读计数只对真正可见的条目生效，否则下架内容还能被继续刷高。
	go func() {
		_ = s.db.Model(&model.NewsArticle{}).Where("id = ?", id).
			UpdateColumn("view_count", gorm.Expr("view_count + 1")).Error
	}()
	return a, nil
}

// Update 管理端编辑。只写提交了的字段，其余保持原值。
//
// 与推送路径的差别：推送接受截断与兜底（爬虫给什么就存什么，脏数据不能拖垮
// 整批），编辑则一律拒绝——后台是人手在改，把超长标题悄悄截断、
// 把不存在的分类悄悄放过，运营看不出自己的输入被改过。
func (s *Service) Update(ctx context.Context, id string, in UpdateInput) (*model.NewsArticle, error) {
	var a model.NewsArticle
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&a).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errs.NotFound("资讯不存在或已过期")
		}
		return nil, err
	}

	// 改动先落在内存对象上，最后用 Select 明确列出改动列统一写回。
	//
	// 不用 map[string]any：tags 是 serializer:json 字段，map 会绕过序列化器
	// 把 []string 直接丢给驱动；而 Select 列出列名后 struct 零值也会写入，
	// 运营把摘要、链接清空时能真正清掉。
	touched := make([]string, 0, 8)
	marked := make(map[string]struct{}, 8)
	mark := func(cols ...string) {
		for _, c := range cols {
			if _, ok := marked[c]; ok {
				continue
			}
			marked[c] = struct{}{}
			touched = append(touched, c)
		}
	}

	oldTitle, oldContent, oldFormat, oldPremium := a.Title, a.Content, a.ContentFormat, a.Premium

	// 原摘要若是正文自动截取的前 120 字，正文改了就该跟着变；
	// 运营手写过的摘要则保持不变——那是他的判断，不该被重新计算覆盖。
	// 旧版本按源码直接截取，历史数据要一并认定为自动摘要，
	// 否则改完正文，摘要还停在 "# 标题" 那一版。
	autoSummary := a.Summary == "" ||
		a.Summary == firstRunes(PlainText(oldFormat, oldContent), 120) ||
		a.Summary == firstRunes(oldContent, 120)

	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" {
			return nil, errs.Validation("标题不能为空")
		}
		if len([]rune(title)) > 300 {
			return nil, errs.Validation("标题不能超过 300 字")
		}
		a.Title = title
		mark("title")
	}

	if in.ContentFormat != nil {
		// 编辑不接受空值：清空格式等于"不知道该怎么解释这串字节"，
		// 而库里必须留一个确定的解释方式。
		if strings.TrimSpace(*in.ContentFormat) == "" {
			return nil, errs.Validation("正文格式不能为空")
		}
		format, ok := NormalizeFormat(*in.ContentFormat)
		if !ok {
			return nil, errs.Validation("正文格式不支持：" + *in.ContentFormat + "（可选 plain / markdown / html）")
		}
		a.ContentFormat = format
		mark("content_format")
	}

	contentTouched := in.Content != nil
	if contentTouched {
		if len(*in.Content) > MaxContent {
			return nil, errs.Validation("正文超过 200KB")
		}
		a.Content = strings.TrimSpace(*in.Content)
		mark("content")
	}

	// 字数按剥离标记后的文字算。格式变了也要重算：同一段 html 从 plain
	// 改成 html，字数会从"含标签"掉到"纯文字"，不重算就一直偏大。
	if contentTouched || in.ContentFormat != nil {
		plain := PlainText(a.ContentFormat, a.Content)
		words := len([]rune(plain))
		if words == 0 {
			words = len([]rune(a.Summary))
		}
		a.WordCount = words
		mark("word_count")
	}

	if in.Summary != nil {
		a.Summary = strings.TrimSpace(*in.Summary)
		mark("summary")
	} else if autoSummary && (contentTouched || in.ContentFormat != nil) {
		if s := firstRunes(PlainText(a.ContentFormat, a.Content), 120); s != a.Summary {
			a.Summary = s
			mark("summary")
		}
	}

	// 指纹只在标题、正文或格式真的变了之后重算：提交了同样的值不该算"内容变更"，
	// 否则上游下次推送会因为指纹不同而误判成一次更新。
	// 格式也算内容的一部分——同样的字节按 markdown 和按纯文本渲染，
	// 读者看到的是两个东西。
	if a.Title != oldTitle || a.Content != oldContent || a.ContentFormat != oldFormat || a.Premium != oldPremium {
		a.ContentHash = contentHash(a.Title, a.ContentFormat, a.Content, a.Premium)
		mark("content_hash")
	}

	if in.Category != nil {
		category := strings.ToLower(strings.TrimSpace(*in.Category))
		if category == "" {
			return nil, errs.Validation("分类不能为空")
		}
		cats, err := s.enabledCategories(ctx)
		if err != nil {
			return nil, err
		}
		if _, ok := cats[category]; !ok {
			return nil, errs.Validation("分类未配置或已停用：" + category)
		}
		a.Category = category
		mark("category")
	}

	if in.Premium != nil {
		a.Premium = *in.Premium
		mark("premium")
	}
	if in.Tags != nil {
		a.Tags = cleanTags(in.Tags)
		mark("tags")
	}
	if in.CoverURL != nil {
		a.CoverURL = strings.TrimSpace(*in.CoverURL)
		mark("cover_url")
	}
	if in.URL != nil {
		a.URL = strings.TrimSpace(*in.URL)
		mark("url")
	}
	if in.Author != nil {
		a.Author = strings.TrimSpace(*in.Author)
		mark("author")
	}
	if in.PublishedAt != nil {
		published := in.PublishedAt.UTC()
		if published.After(time.Now().UTC().Add(24 * time.Hour)) {
			return nil, errs.Validation("发布时间不能超过当前时间 24 小时")
		}
		a.PublishedAt = published
		mark("published_at")
	}

	if len(touched) > 0 {
		if err := s.db.WithContext(ctx).Model(&model.NewsArticle{}).
			Where("id = ?", id).Select(touched).Updates(&a).Error; err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, id, false)
}

// SetStatus 上架或下架。下架后开放接口立刻查不到这条。
func (s *Service) SetStatus(ctx context.Context, id string, status int8) (*model.NewsArticle, error) {
	if status != model.StatusEnabled && status != model.StatusDisabled {
		return nil, errs.Validation("状态只能是 0（下架）或 1（上架）")
	}
	res := s.db.WithContext(ctx).Model(&model.NewsArticle{}).
		Where("id = ?", id).Update("status", status)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		// 状态本来就是这个值时 RowsAffected 也是 0，需要区分"没这条"和"不用改"。
		var count int64
		if err := s.db.WithContext(ctx).Model(&model.NewsArticle{}).
			Where("id = ?", id).Count(&count).Error; err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, errs.NotFound("资讯不存在或已过期")
		}
	}
	return s.Get(ctx, id, false)
}

// ---- 内部 ----

func (s *Service) applyWindow(db *gorm.DB, opt ListOptions) *gorm.DB {
	if opt.Category != "" {
		db = db.Where("category = ?", strings.ToLower(opt.Category))
	}
	if opt.SourceID != "" {
		db = db.Where("source_id = ?", opt.SourceID)
	}
	if opt.Status != nil {
		db = db.Where("status = ?", *opt.Status)
	}
	if opt.From != nil {
		db = db.Where("published_at >= ?", *opt.From)
	}
	if opt.To != nil {
		db = db.Where("published_at <= ?", *opt.To)
	}
	return db
}
