package news

import (
	"context"
	"errors"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strings"
	"time"
)

// Ingest 批量导入。整批在一个事务里写，冲突静默跳过，
// 因此爬虫可以安全重试同一批数据而不会产生重复。
//
// 来源与分类都是白名单：来源不合法整批拒绝（请求级属性，写一半没有意义），
// 分类不合法只把该条计入 invalid（条目级属性，不该拖垮其余数据）。
func (s *Service) Ingest(ctx context.Context, req *IngestRequest) (*IngestResult, error) {
	src, err := s.requireSource(ctx, req.Source)
	if err != nil {
		return nil, err
	}
	cats, err := s.enabledCategories(ctx)
	if err != nil {
		return nil, err
	}
	res := &IngestResult{Source: src.Code, Received: len(req.Items)}
	cutoff := time.Now().UTC().Add(-s.retention)

	now := time.Now().UTC()
	records := make([]*model.NewsArticle, 0, len(req.Items))
	seen := make(map[string]struct{}, len(req.Items))

	for i, it := range req.Items {
		rec, reason := normalizeItem(src, it, now)
		if reason == "" {
			if _, ok := cats[rec.Category]; !ok {
				reason = "分类未配置或已停用：" + rec.Category
			}
		}
		if reason != "" {
			res.Invalid++
			if len(res.Errors) < 20 {
				res.Errors = append(res.Errors, IngestError{Index: i, Reason: reason})
			}
			continue
		}
		// 早于保留窗口的条目直接丢弃：否则刚入库就会被下一轮清理删掉，
		// 白白消耗一次写入，还会让爬虫误以为数据已存档。
		if rec.PublishedAt.Before(cutoff) {
			res.Expired++
			continue
		}
		// 同一批内的重复（爬虫重试时常出现）在这里挡掉，不必交给数据库
		key := rec.SourceID + "|" + rec.ExternalID
		if _, dup := seen[key]; dup {
			res.Duplicate++
			continue
		}
		seen[key] = struct{}{}
		records = append(records, rec)
	}

	if len(records) > 0 {
		acc, upd, dup, err := s.persist(ctx, src.ID, records)
		if err != nil {
			return nil, err
		}
		res.Accepted, res.Updated = acc, upd
		res.Duplicate += dup
	}

	// 统计只做增量累加，避免每次推送都全表 count。
	if res.Accepted > 0 {
		s.db.WithContext(ctx).Model(&model.NewsSource{}).Where("id = ?", src.ID).
			Updates(map[string]any{
				"last_ingest_at": now,
				"total_ingested": gorm.Expr("total_ingested + ?", res.Accepted),
			})
	}
	s.log.Info("资讯导入完成",
		zap.String("source", src.Code), zap.Int("received", res.Received),
		zap.Int("accepted", res.Accepted), zap.Int("duplicate", res.Duplicate),
		zap.Int("invalid", res.Invalid), zap.Int("expired", res.Expired))
	return res, nil
}

// persist 把一批规范化后的条目写库，返回新增、更新、重复的条数。
//
// 不能简单用 OnConflict DoNothing：上游修正标题或正文时，同一个外部 ID 的
// 内容指纹会变，静默跳过等于把更正永久丢弃，运营在后台看到的还是错的那一版。
// 所以先按外部 ID 把本批与库里对一遍——指纹相同才是重复，指纹不同就该覆盖。
//
// 整个写入在一个事务里：插入与更新必须同生共死，否则一半新一半旧，
// 调用方拿到 500 却已经改动了数据。
func (s *Service) persist(ctx context.Context, sourceID string, recs []*model.NewsArticle) (accepted, updated, dup int, err error) {
	ids := make([]string, 0, len(recs))
	for _, r := range recs {
		ids = append(ids, r.ExternalID)
	}
	var rows []existingRow
	if err := s.db.WithContext(ctx).Model(&model.NewsArticle{}).
		Select("id, external_id, content_hash").
		Where("source_id = ? AND external_id IN ?", sourceID, ids).
		Find(&rows).Error; err != nil {
		return 0, 0, 0, err
	}
	old := make(map[string]existingRow, len(rows))
	for _, r := range rows {
		old[r.ExternalID] = r
	}

	inserts := make([]*model.NewsArticle, 0, len(recs))
	updates := make([]*model.NewsArticle, 0, len(recs))
	for _, r := range recs {
		prev, ok := old[r.ExternalID]
		if !ok {
			inserts = append(inserts, r)
			continue
		}
		if prev.ContentHash == r.ContentHash {
			dup++
			continue
		}
		r.ID = prev.ID
		updates = append(updates, r)
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(inserts) > 0 {
			// 并发推送同一条新数据时先到的那笔赢，后到的 RowsAffected 为 0。
			// 这不是错误，对调用方而言它就是重复数据。
			t := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(inserts, 100)
			if t.Error != nil {
				return t.Error
			}
			accepted = int(t.RowsAffected)
			dup += len(inserts) - accepted
		}
		for _, r := range updates {
			// 只覆盖上游该负责的字段。status 故意不在列表里：
			// 运营手动下架的内容，不应该因为上游重推一次就自动重新上架——
			// 下架是运营的决定，不是数据的属性。
			//
			// 用 Select + struct 而不是 map：tags 是 serializer:json 字段，
			// 走 map 会绕过序列化器，把 []string 原样丢给驱动直接报错；
			// 而 Select 明确列出的列即使零值也会写入，
			// 上游把链接、作者清空时能真正清掉。
			t := tx.Model(&model.NewsArticle{}).Where("id = ?", r.ID).
				Select("title", "summary", "content", "content_format", "url", "author",
					"category", "premium", "tags", "cover_url", "content_hash", "word_count", "published_at").
				Updates(r)
			if t.Error != nil {
				return t.Error
			}
			updated += int(t.RowsAffected)
		}
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}
	return accepted, updated, dup, nil
}

// requireSource 按编码取已启用的数据源。
//
// 这里刻意不做自动注册：来源是运营方预先配置的白名单，
// 若允许爬虫自行造源，后台的图标、名称与统计口径都会被逐步污染。
func (s *Service) requireSource(ctx context.Context, code string) (*model.NewsSource, error) {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		return nil, errs.BadRequest("数据源编码不能为空")
	}
	var src model.NewsSource
	err := s.db.WithContext(ctx).Where("code = ?", code).First(&src).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errs.Forbidden(i18n.Tf(ctx, "数据源未配置：{0}，请先在后台「数据源」中创建", code))
		}
		return nil, err
	}
	if src.Status != model.StatusEnabled {
		return nil, errs.Forbidden(i18n.Tf(ctx, "数据源已停用：{0}", src.Code))
	}
	return &src, nil
}

// enabledCategories 返回启用中的分类编码集合，用于逐条校验。
func (s *Service) enabledCategories(ctx context.Context) (map[string]struct{}, error) {
	var codes []string
	if err := s.db.WithContext(ctx).Model(&model.NewsCategory{}).
		Where("status = ?", model.StatusEnabled).Pluck("code", &codes).Error; err != nil {
		return nil, err
	}
	set := make(map[string]struct{}, len(codes))
	for _, c := range codes {
		set[c] = struct{}{}
	}
	return set, nil
}

func normalizeItem(src *model.NewsSource, it IngestItem, now time.Time) (*model.NewsArticle, string) {
	title := strings.TrimSpace(it.Title)
	if title == "" {
		return nil, "标题不能为空"
	}
	if len([]rune(title)) > 300 {
		title = string([]rune(title)[:300])
	}
	if len(it.Content) > MaxContent {
		return nil, "正文超过 200KB"
	}
	format, ok := NormalizeFormat(it.Format)
	if !ok {
		// 格式决定消费端怎么渲染，标错了比标空更危险：一条 html 被当成
		// markdown 会显示成源码，反过来则可能把上游的 <script> 直接执行。
		return nil, "正文格式不支持：" + it.Format + "（可选 plain / markdown / html）"
	}
	content := strings.TrimSpace(it.Content)
	// 摘要与字数都基于去掉标记后的文字：markdown 的 "# " 和 html 的 <p>
	// 不是内容，算进去只会让列表里的摘要一开头就是符号。
	plain := PlainText(format, content)
	summary := strings.TrimSpace(it.Summary)
	if summary == "" && plain != "" {
		summary = firstRunes(plain, 120)
	}
	hash := contentHash(title, format, content, it.Premium)

	ext := strings.TrimSpace(it.ExternalID)
	if ext == "" {
		// 没有外部 ID 时退回内容指纹，保证同一源内重复推送不会重复入库
		ext = "h:" + hash[:32]
	}

	category := strings.ToLower(strings.TrimSpace(it.Category))
	if category == "" {
		// 分类是白名单配置的一部分，不做默认兜底：宁可拒收，
		// 也不要让「没传分类」悄悄堆成一个巨大的 general 桶。
		return nil, "分类不能为空"
	}

	published := now
	if it.PublishedAt != nil && !it.PublishedAt.IsZero() {
		// 统一转 UTC：SQLite 以字符串比较时间，混用偏移会让排序错乱
		published = it.PublishedAt.UTC()
	}
	if published.After(now.Add(24 * time.Hour)) {
		// 允许少量时钟漂移，但明显来自未来的时间视为脏数据
		published = now
	}

	words := len([]rune(plain))
	if words == 0 {
		words = len([]rune(summary))
	}

	return &model.NewsArticle{
		SourceID:      src.ID,
		SourceCode:    src.Code,
		SourceName:    src.Name,
		ExternalID:    ext,
		Title:         title,
		Summary:       summary,
		Content:       content,
		ContentFormat: format,
		URL:           strings.TrimSpace(it.URL),
		Author:        strings.TrimSpace(it.Author),
		Category:      category,
		Premium:       it.Premium,
		Tags:          cleanTags(it.Tags),
		CoverURL:      strings.TrimSpace(it.CoverURL),
		ContentHash:   hash,
		WordCount:     words,
		PublishedAt:   published,
		IngestedAt:    now,
		Status:        model.StatusEnabled,
	}, ""
}
