// Package news 提供资讯聚合能力：批量入库、去重、检索与滚动清理。
//
// 数据是「7 天窗口 + 只追加」的时序数据，因此设计上有几处刻意的取舍：
//   - 不做软删除，过期即物理删除，避免表无限膨胀；
//   - 列表不返回正文，详情单独取，单页响应保持在几十 KB；
//   - 主键与发布时间索引覆盖列表排序，翻页走游标而非深 offset。
package news

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxBatch 单次推送的条数上限。爬虫应拆批而不是一次灌几十 MB。
	MaxBatch = 200
	// MaxContent 单条正文上限，防止异常数据打爆存储。
	MaxContent = 200 << 10
	// cleanupChunk 清理时的单批删除量，避免长事务锁表。
	cleanupChunk = 2000
	// cleanupRounds 单次清理最多处理的批次数，防止任务长时间占用连接。
	cleanupRounds = 50
)

// Service 资讯业务。
type Service struct {
	db        *gorm.DB
	cache     cache.Cache
	log       *zap.Logger
	retention time.Duration
	cfg       *config.Config
	benefits  BenefitChecker
}

// NewService 创建资讯服务。retentionDays <= 0 时按 7 天处理。
func NewService(db *gorm.DB, c cache.Cache, log *zap.Logger, retentionDays int) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	if retentionDays <= 0 {
		retentionDays = 7
	}
	return &Service{
		db: db, cache: c, log: log,
		retention: time.Duration(retentionDays) * 24 * time.Hour,
	}
}

// Retention 返回保留窗口。
func (s *Service) Retention() time.Duration { return s.retention }

// ---- 导入 ----

// IngestItem 爬虫推送的单条资讯。
type IngestItem struct {
	ExternalID string `json:"externalId" binding:"max=160" label:"外部 ID"`
	Title      string `json:"title" label:"标题"`
	Summary    string `json:"summary" label:"摘要"`
	Content    string `json:"content" label:"正文"`
	// Format 正文格式：plain / markdown / html。缺省按 plain 处理。
	// 爬虫必须显式标注，否则 markdown 源码会被当成纯文本、客户端显示一堆星号。
	Format      string     `json:"format" binding:"max=16" label:"正文格式"`
	URL         string     `json:"url" binding:"max=512" label:"原文链接"`
	Author      string     `json:"author" binding:"max=64" label:"作者"`
	Category    string     `json:"category" binding:"max=32" label:"分类"`
	Tags        []string   `json:"tags" label:"标签"`
	CoverURL    string     `json:"coverUrl" binding:"max=512" label:"封面"`
	PublishedAt *time.Time `json:"publishedAt" label:"发布时间"`
	// Premium 标记高级内容：news.premium 开启时仅会员可读正文。
	Premium bool `json:"premium" label:"高级内容"`
}

// IngestRequest 批量推送入参。
type IngestRequest struct {
	Source string       `json:"source" binding:"required,max=32" label:"数据源"`
	Items  []IngestItem `json:"items" binding:"required,min=1,max=200" label:"资讯列表"`
}

// IngestError 单条失败明细，带下标方便爬虫定位。
type IngestError struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

// IngestResult 导入结果。爬虫按 accepted/updated/duplicate/invalid 对账。
//
// accepted 与 updated 必须分开报：前者是"我给了新东西"，后者是"我更正了旧东西"。
// 合成一个数字会让上游无法判断自己推送的到底是增量还是订正，
// 对账时也看不出是不是一直在重复覆盖同一条。
type IngestResult struct {
	Source    string        `json:"source"`
	Received  int           `json:"received"`
	Accepted  int           `json:"accepted"`
	Updated   int           `json:"updated"`
	Duplicate int           `json:"duplicate"`
	Invalid   int           `json:"invalid"`
	Expired   int           `json:"expired"`
	Errors    []IngestError `json:"errors,omitempty"`
}

// existingRow 是去重比对需要的最小投影，只取三列避免把正文读进内存。
type existingRow struct {
	ID          string
	ExternalID  string
	ContentHash string
}

// ---- 查询 ----

// ListOptions 管理端列表筛选。
type ListOptions struct {
	Category string
	SourceID string
	Status   *int8
	From     *time.Time
	To       *time.Time
}

// CursorQuery 开放接口的游标查询。
// 用「发布时间 + ID」做键集分页，避免深翻页时 offset 越来越慢。
type CursorQuery struct {
	Cursor   string
	Limit    int
	Category string
	Source   string
	Keyword  string
	From     *time.Time
	To       *time.Time
}

// CursorPage 游标分页结果。
type CursorPage struct {
	List       []*model.NewsArticle `json:"list"`
	NextCursor string               `json:"nextCursor,omitempty"`
	HasMore    bool                 `json:"hasMore"`
}

// UpdateInput 管理端编辑入参。
//
// 用指针区分"没提交"与"提交了空值"：编辑表单只改标题时不该把正文清空。
// Tags 例外——nil 表示不动，空数组表示明确清空标签。
type UpdateInput struct {
	Title   *string `json:"title"`
	Summary *string `json:"summary"`
	Content *string `json:"content"`
	// ContentFormat 正文格式。运营可以把上游推来的纯文本改成 markdown，
	// 转换由人来做，后端不猜——自动转换是有损的，猜错比不改更糟。
	ContentFormat *string    `json:"contentFormat"`
	Category      *string    `json:"category"`
	Premium       *bool      `json:"premium"`
	Tags          []string   `json:"tags"`
	CoverURL      *string    `json:"coverUrl"`
	URL           *string    `json:"url"`
	Author        *string    `json:"author"`
	PublishedAt   *time.Time `json:"publishedAt"`
}

// Stats 概览统计。窗口固定为保留期，用于管理端看板。
type Stats struct {
	Total      int64       `json:"total"`
	Today      int64       `json:"today"`
	Last24h    int64       `json:"last24h"`
	Categories []CountItem `json:"categories"`
	Sources    []CountItem `json:"sources"`
	Oldest     *time.Time  `json:"oldest"`
}

// CountItem 分组计数。
type CountItem struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// Meta 开放端元数据：客户端一次拉全，用于渲染筛选面板与来源标识。
type Meta struct {
	Sources       []MetaSource   `json:"sources"`
	Categories    []MetaCategory `json:"categories"`
	RetentionDays int            `json:"retentionDays"`
	Total         int64          `json:"total"`
	// Formats 声明本服务会下发哪些正文格式。
	// 客户端据此判断自己能不能渲染；不认识的格式应当降级成纯文本显示，
	// 而不是渲染空白——内容变了而客户端没升级，是常态。
	Formats []string `json:"formats"`
	// Premium 是否开启高级内容会员控制；客户端据此对 premium 条目展示锁标识。
	Premium bool `json:"premium"`
	// FreeWindowDays 非会员可见的历史天数上限；0 表示不限制。
	FreeWindowDays int `json:"freeWindowDays,omitempty"`
}

// MetaSource 来源的对外视图。
type MetaSource struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
	Sort  int    `json:"sort"`
}

// MetaCategory 分类的对外视图。
type MetaCategory struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
	Sort  int    `json:"sort"`
}

// ---- 数据源 ----

// SourceInput 数据源入参。
type SourceInput struct {
	Code     string `json:"code" binding:"required,max=32" label:"编码"`
	Name     string `json:"name" binding:"required,max=64" label:"名称"`
	Kind     string `json:"kind" binding:"omitempty,oneof=crawler api rss" label:"类型"`
	Icon     string `json:"icon" binding:"max=512" label:"图标"`
	Color    string `json:"color" binding:"max=16" label:"颜色"`
	Sort     int    `json:"sort" label:"排序"`
	Homepage string `json:"homepage" binding:"max=255" label:"主页"`
	Status   *int8  `json:"status" binding:"omitempty,oneof=0 1" label:"状态"`
	Remark   string `json:"remark" binding:"max=255" label:"备注"`
}

// ---- 分类 ----

// CategoryInput 分类入参。编码创建后不可修改：
// 资讯表里存的是编码字符串，改了会让历史数据失去归属。
type CategoryInput struct {
	Code   string `json:"code" binding:"required,max=32" label:"编码"`
	Name   string `json:"name" binding:"required,max=64" label:"名称"`
	Icon   string `json:"icon" binding:"max=512" label:"图标"`
	Color  string `json:"color" binding:"max=16" label:"颜色"`
	Sort   int    `json:"sort" label:"排序"`
	Status *int8  `json:"status" binding:"omitempty,oneof=0 1" label:"状态"`
	Remark string `json:"remark" binding:"max=255" label:"备注"`
}

// contentHash 计算内容指纹，用于判断"这条数据变了没有"。
//
// 格式参与计算：同样的字节按 markdown 渲染和按纯文本渲染是两种内容，
// 上游把格式从 plain 改成 markdown 时必须算一次变更，否则消费端永远
// 拿不到新格式。代价是升级后老数据首次重推会被算作一次 updated——
// 一次性、且只会重写同一条，可以接受。
func contentHash(title, format, content string, premium bool) string {
	flag := "free"
	if premium {
		flag = "premium"
	}
	sum := sha256.Sum256([]byte(title + "\n" + format + "\n" + content + "\n" + flag))
	return hex.EncodeToString(sum[:])
}

func cleanTags(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, t := range in {
		t = strings.TrimSpace(t)
		if t == "" || len([]rune(t)) > 32 {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
		if len(out) >= 12 {
			break
		}
	}
	sort.Strings(out)
	return out
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func escapeLike(s string) string {
	// 与 query 包一致，用 ! 作为转义符，避免用户输入 % 时全表扫描
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

func encodeCursor(at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(at.UnixNano(), 10) + "|" + id))
}

func decodeCursor(s string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return time.Time{}, "", err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return time.Time{}, "", errors.New("游标格式错误")
	}
	ns, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, "", err
	}
	// time.Unix 返回本地时区，必须转 UTC：SQLite 按字符串比较时间，
	// 时区偏移不同会让同一时刻被排成两个位置。
	return time.Unix(0, ns).UTC(), parts[1], nil
}

func statusOr(v *int8, def int8) int8 {
	if v == nil {
		return def
	}
	return *v
}
