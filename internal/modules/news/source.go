package news

import (
	"context"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
	"github.com/MITEZ360/tenon/pkg/query"
	"strings"
)

// ListSources 数据源列表。
func (s *Service) ListSources(ctx context.Context, p *query.Params) ([]*model.NewsSource, int64, error) {
	db := p.Filter(s.db.WithContext(ctx).Model(&model.NewsSource{}), map[string]string{
		"code": "code", "name": "name", "status": "status", "kind": "kind",
	})
	db = query.Search(db, p.Keyword, "code", "name")
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*model.NewsSource
	err := db.Order("created_at DESC").Offset(p.Offset()).Limit(p.PageSize).Find(&list).Error
	return list, total, err
}

// CreateSource 新增数据源。
func (s *Service) CreateSource(ctx context.Context, in *SourceInput) (*model.NewsSource, error) {
	code := strings.ToLower(strings.TrimSpace(in.Code))
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.NewsSource{}).Where("code = ?", code).Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, errs.Conflict("数据源编码已存在")
	}
	src := &model.NewsSource{
		Code: code, Name: strings.TrimSpace(in.Name), Kind: in.Kind,
		Icon: strings.TrimSpace(in.Icon), Color: strings.TrimSpace(in.Color), Sort: in.Sort,
		Homepage: in.Homepage, Remark: in.Remark, Status: statusOr(in.Status, model.StatusEnabled),
	}
	if src.Kind == "" {
		src.Kind = model.NewsSourceCrawler
	}
	if err := s.db.WithContext(ctx).Create(src).Error; err != nil {
		return nil, err
	}
	return src, nil
}

// UpdateSource 编辑数据源。
func (s *Service) UpdateSource(ctx context.Context, id string, in *SourceInput) (*model.NewsSource, error) {
	var src model.NewsSource
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&src).Error; err != nil {
		return nil, errs.NotFound("数据源不存在")
	}
	updates := map[string]any{
		"name": strings.TrimSpace(in.Name), "homepage": in.Homepage, "remark": in.Remark,
		"icon": strings.TrimSpace(in.Icon), "color": strings.TrimSpace(in.Color), "sort": in.Sort,
	}
	if in.Kind != "" {
		updates["kind"] = in.Kind
	}
	if in.Status != nil {
		updates["status"] = *in.Status
	}
	if err := s.db.WithContext(ctx).Model(&model.NewsSource{}).Where("id = ?", id).
		Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.sourceByID(ctx, id)
}

// DeleteSource 删除数据源。仍有资讯引用时先禁止，避免历史数据失去归属。
func (s *Service) DeleteSource(ctx context.Context, id string) error {
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.NewsArticle{}).Where("source_id = ?", id).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return errs.Conflict(i18n.Tf(ctx, "该数据源下仍有 {0} 条资讯，请先停用或等待过期", n))
	}
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&model.NewsSource{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("数据源不存在")
	}
	return nil
}

func (s *Service) sourceByID(ctx context.Context, id string) (*model.NewsSource, error) {
	var src model.NewsSource
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&src).Error; err != nil {
		return nil, errs.NotFound("数据源不存在")
	}
	return &src, nil
}
