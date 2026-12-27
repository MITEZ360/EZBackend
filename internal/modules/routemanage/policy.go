package routemanage

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/notify"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// PolicyService 管理接口鉴权方式的后台覆盖。
//
// 定位是"控制面"：它只写库和刷新解析器，鉴权判定始终在 middleware.AuthGate。
// 因此本服务被裁掉（routemanage 模块不启用）时，覆盖表不存在，鉴权完整回到
// 代码默认值，不会出现"表在、规则在、没人能看"的孤儿状态。
type PolicyService struct {
	db     *gorm.DB
	log    *zap.Logger
	res    *routekit.Resolver
	notify *notify.Bus
	mu     sync.Mutex
	synced time.Time
	// sig 是上一次真正生效的覆盖集合指纹。Watch 每 15 秒无脑重载一次，
	// 没有它就只能每次都打日志，一天几千行"覆盖已载入"把有效信息冲掉。
	sig    string
	loaded bool
}

// NewPolicyService 创建覆盖服务。可选传入失效广播总线，写库后通知其它实例
// 立即重载，而不是等轮询周期。
func NewPolicyService(db *gorm.DB, log *zap.Logger, buses ...*notify.Bus) *PolicyService {
	s := &PolicyService{db: db, log: log}
	if len(buses) > 0 {
		s.notify = buses[0]
	}
	return s
}

// Bind 绑定策略解析器。
//
// 由模块 Setup 调用：bootstrap 在模块装配前就把解析器放进 Context，此时
// 注册表还是空的，所以这里只存指针，真正的载入交给 Resync（引擎装配后）。
func (s *PolicyService) Bind(res *routekit.Resolver) {
	s.res = res
}

// PolicyRow 是管理页一行：当前生效策略 + 代码默认 + 是否可改。
type PolicyRow struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	// Kind/Perm 是当前生效值（覆盖优先）。
	Kind string `json:"kind"`
	Perm string `json:"perm,omitempty"`
	// Reason 公开访问的理由。
	Reason string `json:"reason,omitempty"`
	// Source 取值 default / override。
	Source string `json:"source"`
	// DefaultKind/DefaultPerm 是代码里的声明，用于"恢复默认"与对比。
	DefaultKind string `json:"defaultKind"`
	DefaultPerm string `json:"defaultPerm,omitempty"`
	// Fixed 为 true 时后台不可改。
	Fixed bool `json:"fixed"`
	// Group 是接口所在的路由组（public / authed / open）。前端按组分筛，
	// 也用它生成下拉枚举——不带这个字段，前端的组分筛选就是空转。
	Group  string `json:"group"`
	Module string `json:"module"`
	// Stale 为 true 表示覆盖行指向的路由已不存在（改名或删除）。
	Stale bool `json:"stale,omitempty"`
	// Operator/UpdatedAt 记录最后一次调整，stale 行也能看出是谁加的。
	Operator  string     `json:"operator,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	Remark    string     `json:"remark,omitempty"`
}

// Resync 从数据库重建解析器的覆盖集合。
//
// 三级过滤：停用的不生效、指向已消失路由的不生效、代码写死的不生效。
// 过滤后的条数才是真正影响鉴权的数量，日志里报这个数才有意义。
func (s *PolicyService) Resync() error {
	if s.res == nil || s.res.Registry() == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var rows []model.RoutePolicy
	if err := s.db.WithContext(context.Background()).
		Where("status = ?", model.StatusEnabled).Find(&rows).Error; err != nil {
		return err
	}
	out := make([]routekit.Override, 0, len(rows))
	for _, r := range rows {
		if _, ok := s.res.Registry().Lookup(r.Method, r.Path); !ok {
			continue
		}
		out = append(out, routekit.Override{
			Method: r.Method, Path: r.Path, Kind: r.Kind, Perm: r.Perm, Reason: r.Reason,
		})
	}
	applied := s.res.SetOverrides(out)
	s.synced = time.Now()

	// 只在生效集合真的变了的时候打 Info：轮询式重载绝大多数轮次都是空转，
	// 每轮一条日志会让"谁改了鉴权"这件事淹没在噪音里。
	sig := overrideSig(out)
	if !s.loaded || sig != s.sig {
		s.loaded, s.sig = true, sig
		s.log.Info("接口鉴权覆盖已载入",
			zap.Int("覆盖行", len(rows)), zap.Int("生效", applied))
	} else {
		s.log.Debug("接口鉴权覆盖无变化", zap.Int("生效", applied))
	}
	return nil
}

// overrideSig 生成与顺序无关的覆盖集合指纹。
//
// 用排序后的字符串拼接而不是哈希：集合最多几百条，拼接的开销可忽略，
// 而指纹在日志/调试时能直接读出来，比一串哈希有用。
func overrideSig(out []routekit.Override) string {
	if len(out) == 0 {
		return ""
	}
	items := make([]string, 0, len(out))
	for _, o := range out {
		items = append(items, o.Method+" "+o.Path+" "+o.Kind+" "+o.Perm)
	}
	sort.Strings(items)
	return strings.Join(items, "\n")
}

// Watch 定期重载覆盖，保证多实例环境下"改了这边、那边也生效"。
//
// 用轮询而不是发布订阅：覆盖表最多几百行，一次全表读取的代价远低于维护
// 一条订阅通道的复杂度；15 秒的收敛窗口对"改鉴权"这种低频操作完全够用。
func (s *PolicyService) Watch(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 15 * time.Second
	}
	if s.notify != nil {
		cancel := s.notify.Subscribe(notify.TopicRoutePolicy, func() {
			if err := s.Resync(); err != nil {
				s.log.Warn("收到失效信号后重载鉴权覆盖失败", zap.Error(err))
			}
		})
		defer cancel()
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			// 本进程刚写过就跳过，避免把自己的写入再读一遍。
			s.mu.Lock()
			recent := time.Since(s.synced) < every/2
			s.mu.Unlock()
			if recent {
				continue
			}
			if err := s.Resync(); err != nil {
				s.log.Warn("重载鉴权覆盖失败", zap.Error(err))
			}
		}
	}
}

// List 返回接口清单与当前策略。
//
// 数据源是运行时注册表，不是目录文件：进程里没挂的路由不会出现在这里，
// 改了覆盖却找不到路由的行会以 stale 标记列在末尾。
func (s *PolicyService) List() []PolicyRow {
	if s.res == nil || s.res.Registry() == nil {
		return nil
	}
	reg := s.res.Registry()
	routes := reg.Snapshot()

	overrides := s.overrideMap()
	rows := make([]PolicyRow, 0, len(routes)+len(overrides))
	seen := make(map[string]struct{}, len(routes))
	for _, r := range routes {
		k := r.Method + " " + r.Path
		seen[k] = struct{}{}
		row := PolicyRow{
			Method: r.Method, Path: r.Path, Kind: r.Kind, Perm: r.Perm, Reason: r.Reason,
			Source: routekit.SourceDefault, DefaultKind: r.Kind, DefaultPerm: r.Perm,
			Fixed: r.Fixed, Group: r.Group, Module: r.Module,
		}
		if o, ok := overrides[k]; ok {
			row.Kind, row.Perm, row.Source = o.Kind, o.Perm, routekit.SourceOverride
			if o.Reason != "" {
				row.Reason = o.Reason
			}
			row.Operator, row.Remark = o.Operator, o.Remark
			if !o.UpdatedAt.IsZero() {
				t := o.UpdatedAt
				row.UpdatedAt = &t
			}
		}
		rows = append(rows, row)
	}
	// 覆盖行指向的路由已不存在：必须露出来，否则规则会一直是"幽灵"，
	// 而且路由改名后可能匹配到语义完全不同的新接口。
	for k, o := range overrides {
		if _, ok := seen[k]; ok {
			continue
		}
		rows = append(rows, PolicyRow{
			Method: o.Method, Path: o.Path, Kind: o.Kind, Perm: o.Perm,
			Source: routekit.SourceOverride, Stale: true,
			Operator: o.Operator, Remark: o.Remark,
		})
	}
	return rows
}

// SetInput 修改某条接口的鉴权方式。
type SetInput struct {
	Method string `json:"method" binding:"required"`
	Path   string `json:"path" binding:"required"`
	Kind   string `json:"kind" binding:"required"`
	Perm   string `json:"perm"`
	Reason string `json:"reason" binding:"max=255"`
	Remark string `json:"remark" binding:"max=255"`
}

// Set 写入一条覆盖并立即生效。
func (s *PolicyService) Set(ctx context.Context, in SetInput, actor string) error {
	if s.res == nil || s.res.Registry() == nil {
		return errs.Internal("策略解析器未就绪")
	}
	def, ok := s.res.Registry().Lookup(in.Method, in.Path)
	if !ok {
		return errs.NotFound("接口不存在，可能已被删除或改名")
	}
	ov, err := routekit.ValidateOverride(routekit.Override{
		Method: in.Method, Path: in.Path, Kind: in.Kind, Perm: in.Perm, Reason: in.Reason,
	}, def)
	if err != nil {
		return errs.BadRequest(err.Error())
	}

	// 与默认完全一致就没有必要留覆盖行：多一行差异，就多一处将来会过期的配置。
	if ov.Kind == def.Kind && ov.Perm == def.Perm && ov.Reason == def.Reason {
		if err := s.Reset(ctx, in.Method, in.Path, actor); err != nil {
			return err
		}
		return nil
	}

	row := model.RoutePolicy{
		Method: ov.Method, Path: ov.Path, Kind: ov.Kind, Perm: ov.Perm,
		Reason: ov.Reason, Status: model.StatusEnabled, Remark: in.Remark, Operator: actor,
	}
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "method"}, {Name: "path"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"kind", "perm", "reason", "status", "remark", "operator", "updated_at", "deleted_at",
		}),
	}).Create(&row).Error; err != nil {
		return err
	}
	if err := s.Resync(); err != nil {
		return err
	}
	s.publish()
	return nil
}

// Reset 删除覆盖，回到代码默认。
func (s *PolicyService) Reset(ctx context.Context, method, path, actor string) error {
	if err := s.db.WithContext(ctx).
		Where("method = ? AND path = ?", method, path).
		Delete(&model.RoutePolicy{}).Error; err != nil {
		return err
	}
	s.log.Info("接口鉴权恢复默认",
		zap.String("method", method), zap.String("path", path), zap.String("actor", actor))
	if err := s.Resync(); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *PolicyService) publish() {
	if s.notify != nil {
		s.notify.Publish(context.Background(), notify.TopicRoutePolicy)
	}
}

func (s *PolicyService) overrideMap() map[string]model.RoutePolicy {
	var rows []model.RoutePolicy
	if err := s.db.WithContext(context.Background()).
		Where("status = ?", model.StatusEnabled).Find(&rows).Error; err != nil {
		s.log.Warn("读取鉴权覆盖失败", zap.Error(err))
		return map[string]model.RoutePolicy{}
	}
	out := make(map[string]model.RoutePolicy, len(rows))
	for _, r := range rows {
		out[r.Method+" "+r.Path] = r
	}
	return out
}
