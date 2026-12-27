// Package audit 提供登录日志、操作审计日志与在线会话管理，审计写入为异步批量落库。
package audit

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
	"github.com/MITEZ360/tenon/pkg/telemetry"
)

// Service 审计服务，实现 middleware.Auditor。
type Service struct {
	db    *gorm.DB
	cache cache.Cache
	log   *zap.Logger
	ch    chan *model.OperationLog
	done  chan struct{}
	// stopped 在 worker 真正退出（已落盘）后关闭，供 Close 等待
	stopped chan struct{}
	drops   atomic.Int64
}

// NewService 创建审计服务并启动异步写入协程。
func NewService(db *gorm.DB, c cache.Cache, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	s := &Service{db: db, cache: c, log: log, ch: make(chan *model.OperationLog, 1024),
		done: make(chan struct{}), stopped: make(chan struct{})}
	go s.worker()
	return s
}

// Push 投递审计日志。默认队列满立即丢弃（非阻塞），强合规模式按配置
// 最多等待 200ms 背压；无论哪种策略，丢弃都会计入指标并限频告警。
func (s *Service) Push(entry *model.OperationLog) {
	policy := ""
	if cfg := config.Get(); cfg != nil {
		policy = cfg.Audit.DropPolicy
	}
	if policy == "block" {
		timer := time.NewTimer(200 * time.Millisecond)
		defer timer.Stop()
		select {
		case s.ch <- entry:
			return
		case <-timer.C:
		case <-s.done:
			return
		}
	} else {
		select {
		case s.ch <- entry:
			return
		default:
		}
	}
	n := s.drops.Add(1)
	telemetry.ObserveAuditDropped()
	// 队列满时每条都打 Warn 会反过来放大日志量，只在首条与每 100 条时告警。
	if n == 1 || n%100 == 0 {
		s.log.Warn("审计队列已满，丢弃日志", zap.String("path", entry.Path), zap.Int64("dropped", n))
	}
}

func (s *Service) worker() {
	defer close(s.stopped)
	batch := make([]*model.OperationLog, 0, 100)
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := s.db.CreateInBatches(batch, 50).Error; err != nil {
			s.log.Error("写入审计日志失败", zap.Error(err))
		}
		batch = batch[:0]
	}
	for {
		select {
		case <-s.done:
			// 退出前把队列里剩下的都收进批次再写：队列非空时直接 return，
			// 那些已经 Push 成功的日志就永远不会落库，等于审计凭空少一段。
			for {
				select {
				case e := <-s.ch:
					batch = append(batch, e)
					if len(batch) >= 100 {
						flush()
					}
				default:
					flush()
					return
				}
			}
		case e := <-s.ch:
			batch = append(batch, e)
			if len(batch) >= 100 {
				flush()
			}
		case <-tk.C:
			flush()
		}
	}
}

// Close 停止接收、落盘剩余日志，并等到落盘完成再返回。
//
// 调用方（main 的关停流程）需要「返回即已持久化」，否则进程随后退出会截断写入。
func (s *Service) Close() {
	select {
	case <-s.done:
	default:
		close(s.done)
	}
	<-s.stopped
}

// LoginLogs 登录日志分页。
func (s *Service) LoginLogs(ctx context.Context, p *query.Params) ([]*model.LoginLog, int64, error) {
	allowed := map[string]string{"username": "username", "ip": "ip", "status": "status", "created_at": "created_at"}
	db := p.Filter(s.db.WithContext(ctx).Model(&model.LoginLog{}), allowed)
	db = query.Search(db, p.Keyword, "username", "ip", "message")
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*model.LoginLog
	err := db.Order(p.Order(map[string]string{"created_at": "created_at"}, "created_at DESC")).
		Offset(p.Offset()).Limit(p.PageSize).Find(&list).Error
	return list, total, err
}

// OperationLogs 操作日志分页。
func (s *Service) OperationLogs(ctx context.Context, p *query.Params) ([]*model.OperationLog, int64, error) {
	allowed := map[string]string{"username": "username", "module": "module", "method": "method",
		"status": "status", "created_at": "created_at", "user_id": "user_id", "trace_id": "trace_id"}
	db := p.Filter(s.db.WithContext(ctx).Model(&model.OperationLog{}), allowed)
	// 关键字也搜链路号：运维拿到报错截图里的 traceId，直接粘进搜索框就能
	// 定位到那一条，不必先记住是谁、在哪个模块操作的。
	db = query.Search(db, p.Keyword, "username", "path", "module", "action", "trace_id")
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*model.OperationLog
	err := db.Select("id, user_id, username, module, action, method, path, ip, status, cost_ms, trace_id, error, created_at").
		Order(p.Order(map[string]string{"created_at": "created_at"}, "created_at DESC")).
		Offset(p.Offset()).Limit(p.PageSize).Find(&list).Error
	return list, total, err
}

// traceLogLimit 是单条链路返回记录数的上限。
// 一条请求通常只有几条审计记录；出现几百条说明链路号被复用或数据异常，
// 这时截断比返回一个几 MB 的响应更安全。
const traceLogLimit = 200

// TraceLogs 按链路号返回一次请求涉及的全部审计记录，按时间正序。
//
// 链路号由入口中间件生成并透传到日志、审计与出站调用。它存在的意义就是
// 「把一次请求做过的事按顺序还原」——因此这里不分页，只给上限；排序用
// created_at + id，同一毫秒内的多条也能稳定先后。
func (s *Service) TraceLogs(ctx context.Context, traceID string) ([]*model.OperationLog, error) {
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		return nil, errs.BadRequest("缺少链路号")
	}
	var list []*model.OperationLog
	err := s.db.WithContext(ctx).Model(&model.OperationLog{}).
		Where("trace_id = ?", traceID).
		Order("created_at ASC, id ASC").
		Limit(traceLogLimit).
		Find(&list).Error
	return list, err
}

// GetOperationLog 操作日志详情。
func (s *Service) GetOperationLog(ctx context.Context, id string) (*model.OperationLog, error) {
	var l model.OperationLog
	if err := s.db.WithContext(ctx).First(&l, "id = ?", id).Error; err != nil {
		return nil, errs.NotFound("日志不存在")
	}
	return &l, nil
}

// ClearLoginLogs 清理指定天数之前的登录日志。
func (s *Service) ClearLoginLogs(ctx context.Context, days int) (int64, error) {
	if days <= 0 {
		days = 30
	}
	before := time.Now().AddDate(0, 0, -days)
	res := s.db.WithContext(ctx).Where("created_at < ?", before).Delete(&model.LoginLog{})
	return res.RowsAffected, res.Error
}

// ClearOperationLogs 清理指定天数之前的操作日志。
func (s *Service) ClearOperationLogs(ctx context.Context, days int) (int64, error) {
	if days <= 0 {
		days = 30
	}
	before := time.Now().AddDate(0, 0, -days)
	res := s.db.WithContext(ctx).Where("created_at < ?", before).Delete(&model.OperationLog{})
	return res.RowsAffected, res.Error
}

// OnlineSession 在线会话视图。
type OnlineSession struct {
	ID         string    `json:"id"`
	UserID     string    `json:"userId"`
	Username   string    `json:"username"`
	Nickname   string    `json:"nickname"`
	IP         string    `json:"ip"`
	Browser    string    `json:"browser"`
	OS         string    `json:"os"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	LoginAt    time.Time `json:"loginAt"`
}

// Online 在线用户列表。
func (s *Service) Online(ctx context.Context, p *query.Params) ([]*OnlineSession, int64, error) {
	db := s.db.WithContext(ctx).Table("sys_session AS s").
		Joins("JOIN sys_user AS u ON u.id = s.user_id").
		Where("s.revoked = ? AND s.expires_at > ? AND u.deleted_at IS NULL", false, time.Now())
	if kw := p.Keyword; kw != "" {
		db = db.Where("u.username LIKE ? OR u.nickname LIKE ? OR s.ip LIKE ?", "%"+kw+"%", "%"+kw+"%", "%"+kw+"%")
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []*OnlineSession
	err := db.Select("s.id, s.user_id, u.username, u.nickname, s.ip, s.browser, s.os, s.last_seen_at, s.created_at AS login_at").
		Order("s.last_seen_at DESC").Offset(p.Offset()).Limit(p.PageSize).Scan(&list).Error
	return list, total, err
}

// Kick 强制下线指定会话。
func (s *Service) Kick(ctx context.Context, sessionID string) error {
	// 带上 revoked = false：已下线的会话再踢一次应返回 404（"不存在或已下线"），
	// 而不是被 SQL 当成"更新了 1 行"静默成功。
	res := s.db.WithContext(ctx).Model(&model.Session{}).
		Where("id = ? AND revoked = ?", sessionID, false).
		Update("revoked", true)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("会话不存在或已下线")
	}
	_ = s.cache.Delete(ctx, "sess:"+sessionID)
	return nil
}

// CleanupSessions 清理过期会话记录。
func (s *Service) CleanupSessions(ctx context.Context, days int) (int64, error) {
	if days <= 0 {
		days = 7
	}
	before := time.Now().AddDate(0, 0, -days)
	res := s.db.WithContext(ctx).Where("expires_at < ?", before).Delete(&model.Session{})
	return res.RowsAffected, res.Error
}
