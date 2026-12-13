package news

import (
	"context"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/i18n"
	"strings"
)

// ListCategories 分类全量列表，附带资讯条数。
// 分类属于低频配置，数量一般在几十条内，分页反而增加前端拼装成本。
func (s *Service) ListCategories(ctx context.Context) ([]*model.NewsCategory, error) {
	var list []*model.NewsCategory
	if err := s.db.WithContext(ctx).Order("sort ASC, created_at ASC").Find(&list).Error; err != nil {
		return nil, err
	}
	var rows []struct {
		Category string
		Count    int64
	}
	if err := s.db.WithContext(ctx).Model(&model.NewsArticle{}).
		Select("category, COUNT(*) AS count").Group("category").Scan(&rows).Error; err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		counts[r.Category] = r.Count
	}
	for _, c := range list {
		c.ArticleCount = counts[c.Code]
	}
	return list, nil
}

// CreateCategory 新增分类。
func (s *Service) CreateCategory(ctx context.Context, in *CategoryInput) (*model.NewsCategory, error) {
	code := strings.ToLower(strings.TrimSpace(in.Code))
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.NewsCategory{}).
		Where("code = ?", code).Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, errs.Conflict("分类编码已存在")
	}
	cat := &model.NewsCategory{
		Code: code, Name: strings.TrimSpace(in.Name), Icon: strings.TrimSpace(in.Icon),
		Color: strings.TrimSpace(in.Color), Sort: in.Sort, Remark: in.Remark,
		Status: statusOr(in.Status, model.StatusEnabled),
	}
	if err := s.db.WithContext(ctx).Create(cat).Error; err != nil {
		return nil, err
	}
	return cat, nil
}

// UpdateCategory 编辑分类。编码不可改，只更新展示与状态。
func (s *Service) UpdateCategory(ctx context.Context, id string, in *CategoryInput) (*model.NewsCategory, error) {
	var cat model.NewsCategory
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&cat).Error; err != nil {
		return nil, errs.NotFound("分类不存在")
	}
	updates := map[string]any{
		"name": strings.TrimSpace(in.Name), "icon": strings.TrimSpace(in.Icon),
		"color": strings.TrimSpace(in.Color), "sort": in.Sort, "remark": in.Remark,
	}
	if in.Status != nil {
		updates["status"] = *in.Status
	}
	if err := s.db.WithContext(ctx).Model(&model.NewsCategory{}).Where("id = ?", id).
		Updates(updates).Error; err != nil {
		return nil, err
	}
	var out model.NewsCategory
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&out).Error; err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteCategory 删除分类。仍有资讯引用时禁止，
// 否则这些资讯会变成筛选项里的孤儿。
func (s *Service) DeleteCategory(ctx context.Context, id string) error {
	var cat model.NewsCategory
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&cat).Error; err != nil {
		return errs.NotFound("分类不存在")
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.NewsArticle{}).
		Where("category = ?", cat.Code).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return errs.Conflict(i18n.Tf(ctx, "该分类下仍有 {0} 条资讯，请先停用或等待过期", n))
	}
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&model.NewsCategory{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("分类不存在")
	}
	return nil
}
