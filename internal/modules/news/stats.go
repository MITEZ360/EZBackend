package news

import (
	"context"
	"github.com/MITEZ360/tenon/internal/model"
	"go.uber.org/zap"
	"time"
)

// Stats 返回概览数据。
func (s *Service) Stats(ctx context.Context) (*Stats, error) {
	out := &Stats{}
	db := s.db.WithContext(ctx).Model(&model.NewsArticle{})
	if err := db.Count(&out.Total).Error; err != nil {
		return nil, err
	}
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UTC()
	s.db.WithContext(ctx).Model(&model.NewsArticle{}).Where("published_at >= ?", dayStart).Count(&out.Today)
	s.db.WithContext(ctx).Model(&model.NewsArticle{}).Where("published_at >= ?", now.UTC().Add(-24*time.Hour)).Count(&out.Last24h)

	s.groupCount(ctx, "category", &out.Categories)
	// 按来源编码而不是名称分组：两个来源重名时会并成一条，统计就对不上。
	s.groupCount(ctx, "source_code", &out.Sources)

	var oldest model.NewsArticle
	if err := s.db.WithContext(ctx).Order("published_at ASC").Limit(1).Find(&oldest).Error; err == nil && oldest.ID != "" {
		out.Oldest = &oldest.PublishedAt
	}
	return out, nil
}

func (s *Service) groupCount(ctx context.Context, col string, out *[]CountItem) {
	var rows []CountItem
	s.db.WithContext(ctx).Model(&model.NewsArticle{}).
		Select(col + " AS name, COUNT(*) AS count").
		Group(col).Order("count DESC").Limit(12).Scan(&rows)
	*out = rows
}

// BuildMeta 组装开放端元数据。只下发启用项，顺序由后台排序字段决定。
func (s *Service) BuildMeta(ctx context.Context) (*Meta, error) {
	out := &Meta{
		Sources:        []MetaSource{},
		Categories:     []MetaCategory{},
		RetentionDays:  int(s.retention.Hours() / 24),
		Formats:        model.ContentFormats,
		Premium:        s.PremiumEnabled(),
		FreeWindowDays: s.FreeWindowDays(),
	}
	var srcs []*model.NewsSource
	if err := s.db.WithContext(ctx).Where("status = ?", model.StatusEnabled).
		Order("sort ASC, created_at ASC").Find(&srcs).Error; err != nil {
		return nil, err
	}
	for _, v := range srcs {
		out.Sources = append(out.Sources, MetaSource{
			Code: v.Code, Name: v.Name, Kind: v.Kind,
			Icon: v.Icon, Color: v.Color, Sort: v.Sort,
		})
	}
	var cats []*model.NewsCategory
	if err := s.db.WithContext(ctx).Where("status = ?", model.StatusEnabled).
		Order("sort ASC, created_at ASC").Find(&cats).Error; err != nil {
		return nil, err
	}
	for _, v := range cats {
		out.Categories = append(out.Categories, MetaCategory{
			Code: v.Code, Name: v.Name, Icon: v.Icon, Color: v.Color, Sort: v.Sort,
		})
	}
	s.db.WithContext(ctx).Model(&model.NewsArticle{}).
		Where("published_at >= ?", time.Now().UTC().Add(-s.retention)).Count(&out.Total)
	return out, nil
}

// Cleanup 删除超过保留窗口的资讯，返回删除条数。
//
// 分批硬删而不是一条 DELETE：大表一次性删除会长时间持有写锁，
// 在 SQLite 上表现为整个服务卡顿，在 MySQL 上会撑大 undo。
func (s *Service) Cleanup(ctx context.Context, days int) (int64, error) {
	if days <= 0 {
		days = int(s.retention / (24 * time.Hour))
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)
	var total int64
	for round := 0; round < cleanupRounds; round++ {
		var ids []string
		err := s.db.WithContext(ctx).Model(&model.NewsArticle{}).
			Where("published_at < ?", cutoff).Limit(cleanupChunk).Pluck("id", &ids).Error
		if err != nil {
			return total, err
		}
		if len(ids) == 0 {
			break
		}
		res := s.db.WithContext(ctx).Where("id IN ?", ids).Delete(&model.NewsArticle{})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if len(ids) < cleanupChunk {
			break
		}
	}
	if total > 0 {
		s.log.Info("资讯清理完成", zap.Int64("deleted", total), zap.String("cutoff", cutoff.Format(time.RFC3339)))
	}
	return total, nil
}
