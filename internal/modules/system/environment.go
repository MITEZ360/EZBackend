package system

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/query"
)

// EnvironmentService 环境清单业务。
//
// 环境清单解决的是「这套控制台之外还有谁」：名称、地址、配色。它不参与
// 请求转发，也不做健康探测——跨环境跳转是整站跳转（不同端口/域名就是不同源，
// 登录态天然不共享），所以这里只需要把地址拼对、把当前环境标出来。
type EnvironmentService struct {
	db  *gorm.DB
	cfg *config.Config
}

// NewEnvironmentService 创建环境服务。
func NewEnvironmentService(db *gorm.DB, cfg *config.Config) *EnvironmentService {
	return &EnvironmentService{db: db, cfg: cfg}
}

// 常见环境标识的默认展示名与配色。
//
// 生产红、测试橙、开发蓝是运维界面的通用约定（K8s Dashboard、Argo CD、
// Sentry 的环境徽标都遵循同一套直觉）：越危险的环境越暖、越显眼。
// 只在自动建记录时用作初值，之后以管理员配置的为准。
var (
	defaultEnvNames = map[string]string{
		"dev": "开发环境", "test": "测试环境", "prod": "生产环境",
		"staging": "预发布环境", "pre": "预发布环境", "local": "本地环境",
	}
	defaultEnvColors = map[string]string{
		"prod": "#f04438", "staging": "#f79009", "pre": "#f79009",
		"test": "#f79009", "dev": "#6366f1", "local": "#12b76a",
	}
)

// SyncDeclared 把配置文件里声明的环境同步进清单，启动时调用。
//
// 与内置菜单同一套规则：**结构跟着配置走，运营字段归管理员**。
//
//   - 配置里新出现的环境：建记录，名称/配色/排序用声明值打底；
//   - 已存在的：只对齐地址（scheme / host / port），并把来源标成 config，
//     名称、主题色、排序、启停是管理员改过的，不覆盖；
//   - 配置里删掉的环境：保留记录并降回 ui 来源，由管理员决定删不删。
//     配置删了就跟着删数据是不可逆的，配置回滚时还得再录一遍。
//
// 不做"配置里没写就清空清单"：数据库里可能有正在用的手工条目，静默删掉
// 等于让页头的入口凭空消失。
func (s *EnvironmentService) SyncDeclared(ctx context.Context) error {
	declared := s.cfg.App.Environments
	keep := make([]string, 0, len(declared))
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i := range declared {
			d := declared[i]
			env := strings.ToLower(strings.TrimSpace(d.Env))
			scheme := strings.ToLower(strings.TrimSpace(d.Scheme))
			if scheme == "" {
				scheme = "http"
			}
			keep = append(keep, env)

			var row model.SysEnvironment
			err := tx.Where("env = ?", env).First(&row).Error
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				name := strings.TrimSpace(d.Name)
				if name == "" {
					name = envDefaultName(env)
				}
				color := strings.TrimSpace(d.Color)
				if color == "" {
					color = envDefaultColor(env)
				}
				row := model.SysEnvironment{
					Name: name, Env: env, Scheme: scheme,
					Host: strings.TrimSpace(d.Host), Port: d.Port, Color: color,
					Sort: d.Sort, Source: model.EnvSourceConfig, Status: model.StatusEnabled,
				}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			case err != nil:
				return err
			default:
				updates := map[string]any{}
				if row.Scheme != scheme {
					updates["scheme"] = scheme
				}
				if h := strings.TrimSpace(d.Host); row.Host != h {
					updates["host"] = h
				}
				if row.Port != d.Port {
					updates["port"] = d.Port
				}
				if row.Source != model.EnvSourceConfig {
					updates["source"] = model.EnvSourceConfig
				}
				if len(updates) > 0 {
					if err := tx.Model(&model.SysEnvironment{}).
						Where("id = ?", row.ID).Updates(updates).Error; err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.demoteExcept(ctx, keep)
}

// demoteExcept 把配置里已经没有的条目降回 ui 来源，交回管理员处置。
// keep 为空表示配置里一条都没写，全部降回。
func (s *EnvironmentService) demoteExcept(ctx context.Context, keep []string) error {
	q := s.db.WithContext(ctx).Model(&model.SysEnvironment{}).
		Where("source = ?", model.EnvSourceConfig)
	if len(keep) > 0 {
		q = q.Where("env NOT IN ?", keep)
	}
	return q.Update("source", model.EnvSourceUI).Error
}

// EnsureCurrent 保证「本环境」在清单里存在且唯一，启动时调用。
//
// 身份来自 app.env 而不是数据库里的某条标记：同一份二进制换配置就是另一套
// 环境，让运维在页面上勾选「我是谁」必然出错。数据库里那条记录只承载展示
// 信息（叫什么、什么颜色、地址填什么），找不到就按标识补一条默认的。
func (s *EnvironmentService) EnsureCurrent(ctx context.Context) error {
	env := strings.TrimSpace(s.cfg.App.Env)
	if env == "" {
		env = "dev"
	}
	var row model.SysEnvironment
	err := s.db.WithContext(ctx).Where("env = ?", env).First(&row).Error
	switch {
	case err == nil:
		// 已存在：只校正 current 标记，不动管理员改过的名称与配色。
	case err == gorm.ErrRecordNotFound:
		row = model.SysEnvironment{
			Name:   envDefaultName(env),
			Env:    env,
			Scheme: "http",
			Color:  envDefaultColor(env),
			Status: model.StatusEnabled,
		}
		if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}
	default:
		return err
	}
	return s.syncCurrent(ctx)
}

// syncCurrent 把 current 标记收敛到 app.env 指向的那一条。
//
// 分两条语句而不是一条 CASE 表达式：布尔值与标识的比较在各家方言里的写法
// 不同（SQLite 用 =1、PostgreSQL 用 IS TRUE），拆开就没有方言差异。
func (s *EnvironmentService) syncCurrent(ctx context.Context) error {
	env := strings.TrimSpace(s.cfg.App.Env)
	if env == "" {
		env = "dev"
	}
	if err := s.db.WithContext(ctx).Model(&model.SysEnvironment{}).
		Where("current = ?", true).Update("current", false).Error; err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&model.SysEnvironment{}).
		Where("env = ?", env).Update("current", true).Error
}

// EnvironmentView 是返回给前端的展示结构，多了拼好的跳转地址。
type EnvironmentView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Env       string    `json:"env"`
	Scheme    string    `json:"scheme"`
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	URL       string    `json:"url"`
	Color     string    `json:"color"`
	Current   bool      `json:"current"`
	Source    string    `json:"source"`
	Sort      int       `json:"sort"`
	Status    int8      `json:"status"`
	Remark    string    `json:"remark,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

func viewOf(e *model.SysEnvironment) EnvironmentView {
	src := e.Source
	if src == "" {
		src = model.EnvSourceUI
	}
	return EnvironmentView{
		ID: e.ID, Name: e.Name, Env: e.Env, Scheme: e.Scheme, Host: e.Host, Port: e.Port,
		URL: BuildEnvURL(e.Scheme, e.Host, e.Port), Color: e.Color, Current: e.Current,
		Source: src, Sort: e.Sort, Status: e.Status, Remark: e.Remark, CreatedAt: e.CreatedAt,
	}
}

// BuildEnvURL 拼出跳转地址：不带路径，默认端口省略。
//
// 只接受 host + port 两个字段，不接受完整 URL：拼装逻辑集中在一处，
// 前端不必再判空、也不必担心有人把 http:// 写进 host 造成 http://http://。
func BuildEnvURL(scheme, host string, port int) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if scheme == "" {
		scheme = "http"
	}
	if port == 0 || (scheme == "http" && port == 80) || (scheme == "https" && port == 443) {
		return scheme + "://" + host
	}
	return scheme + "://" + host + ":" + strconv.Itoa(port)
}

// List 环境清单分页（设置页使用）。
func (s *EnvironmentService) List(ctx context.Context, p *query.Params) ([]EnvironmentView, int64, error) {
	allowed := map[string]string{"name": "name", "env": "env", "status": "status", "created_at": "created_at"}
	db := p.Filter(s.db.WithContext(ctx).Model(&model.SysEnvironment{}), allowed)
	db = query.Search(db, p.Keyword, "name", "env", "host", "remark")
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.SysEnvironment
	err := db.Order("current DESC, sort ASC, created_at ASC").
		Offset(p.Offset()).Limit(p.PageSize).Find(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	out := make([]EnvironmentView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOf(&rows[i]))
	}
	return out, total, nil
}

// Switchable 返回可跳转的环境（登录后可见，供页头下拉使用）。
//
// 只返回启用的：停用表示"这套环境已经下线"，还留在下拉里就是给运维挖坑。
func (s *EnvironmentService) Switchable(ctx context.Context) ([]EnvironmentView, error) {
	var rows []model.SysEnvironment
	err := s.db.WithContext(ctx).Where("status = ?", model.StatusEnabled).
		Order("current DESC, sort ASC, created_at ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]EnvironmentView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOf(&rows[i]))
	}
	return out, nil
}

// EnvPublic 是公开接口返回的本环境信息：登录页与控制台页头都要用。
type EnvPublic struct {
	Name     string `json:"name"`
	Env      string `json:"env"`
	Color    string `json:"color"`
	SiteName string `json:"siteName"`
	Version  string `json:"version"`
}

// Public 返回本环境标识（无需登录）。
//
// 只暴露自己的名称/配色，不下发环境清单：清单里是内网 IP 与端口，
// 匿名可见等于把拓扑图挂在公网上。
func (s *EnvironmentService) Public(ctx context.Context) (*EnvPublic, error) {
	env := strings.TrimSpace(s.cfg.App.Env)
	if env == "" {
		env = "dev"
	}
	var row model.SysEnvironment
	out := &EnvPublic{Env: env, Name: envDefaultName(env), Color: envDefaultColor(env),
		SiteName: s.cfg.App.Name, Version: s.cfg.App.Version}
	if err := s.db.WithContext(ctx).Where("env = ?", env).First(&row).Error; err == nil {
		if row.Name != "" {
			out.Name = row.Name
		}
		if row.Color != "" {
			out.Color = row.Color
		}
	}
	return out, nil
}

// EnvironmentInput 环境入参。
type EnvironmentInput struct {
	Name   string `json:"name" binding:"required,max=64" label:"环境名称"`
	Env    string `json:"env" binding:"required,max=32" label:"环境标识"`
	Scheme string `json:"scheme" binding:"omitempty,oneof=http https" label:"协议"`
	Host   string `json:"host" binding:"max=128" label:"地址"`
	Port   int    `json:"port" binding:"omitempty,min=0,max=65535" label:"端口"`
	Color  string `json:"color" binding:"max=16" label:"主题色"`
	Sort   int    `json:"sort"`
	Status *int8  `json:"status" binding:"omitempty,oneof=0 1" label:"状态"`
	Remark string `json:"remark" binding:"max=255" label:"备注"`
}

var (
	envCodePattern  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	envColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// normalize 校验并规整入参，返回给 Create/Update 共用的字段集合。
func (in *EnvironmentInput) normalize() (map[string]any, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Env = strings.ToLower(strings.TrimSpace(in.Env))
	in.Host = strings.TrimSpace(in.Host)
	in.Scheme = strings.ToLower(strings.TrimSpace(in.Scheme))
	in.Color = strings.TrimSpace(in.Color)

	if in.Name == "" {
		return nil, errs.Validation("环境名称不能为空")
	}
	if !envCodePattern.MatchString(in.Env) {
		return nil, errs.Validation("环境标识只能是小写字母开头，含小写字母、数字、下划线或短横线")
	}
	if in.Color != "" && !envColorPattern.MatchString(in.Color) {
		return nil, errs.Validation("主题色需为 #RRGGBB 形式")
	}
	// 地址填成完整 URL 是最常见的误填，这里直接纠正而不是报错：
	// 把协议摘出来放进 scheme，剩下的当 host，用户看到的仍是自己填的样子。
	if strings.Contains(in.Host, "://") {
		parts := strings.SplitN(in.Host, "://", 2)
		if parts[0] == "http" || parts[0] == "https" {
			in.Scheme = parts[0]
		}
		in.Host = parts[1]
	}
	if i := strings.IndexByte(in.Host, '/'); i >= 0 {
		return nil, errs.Validation("地址只填 IP 或域名，不要带路径")
	}
	// host 里带端口同样常见（10.0.0.5:9020），拆到 port 上，避免拼出双端口。
	if i := strings.LastIndexByte(in.Host, ':'); i >= 0 {
		if n, err := strconv.Atoi(in.Host[i+1:]); err == nil && n > 0 && n <= 65535 {
			in.Port = n
			in.Host = in.Host[:i]
		}
	}
	if in.Scheme == "" {
		in.Scheme = "http"
	}
	return map[string]any{
		"name": in.Name, "env": in.Env, "scheme": in.Scheme, "host": in.Host,
		"port": in.Port, "color": in.Color, "sort": in.Sort, "remark": in.Remark,
	}, nil
}

// Create 新增环境。
func (s *EnvironmentService) Create(ctx context.Context, in *EnvironmentInput) (*EnvironmentView, error) {
	if _, err := in.normalize(); err != nil {
		return nil, err
	}
	var n int64
	s.db.WithContext(ctx).Model(&model.SysEnvironment{}).Where("env = ?", in.Env).Count(&n)
	if n > 0 {
		return nil, errs.Conflict("该环境标识已存在")
	}
	row := &model.SysEnvironment{
		Name: in.Name, Env: in.Env, Scheme: in.Scheme, Host: in.Host, Port: in.Port,
		Color: in.Color, Sort: in.Sort, Remark: in.Remark,
		Source: model.EnvSourceUI,
		Status: statusOr(in.Status),
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	// 新增的可能正是本环境（比如从空库起、先建了别的再补自己），统一收敛一次。
	if err := s.syncCurrent(ctx); err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).First(row, "id = ?", row.ID).Error; err != nil {
		return nil, err
	}
	v := viewOf(row)
	return &v, nil
}

// Update 更新环境。
func (s *EnvironmentService) Update(ctx context.Context, id string, in *EnvironmentInput) error {
	fields, err := in.normalize()
	if err != nil {
		return err
	}
	var row model.SysEnvironment
	if err := s.db.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		return errs.NotFound("环境不存在")
	}
	// 配置声明的条目：标识与地址归配置，页面只能改运营字段。
	// 报错而不是静默丢弃——运维改完地址点保存、重启后又变回去，更难排查。
	if row.Source == model.EnvSourceConfig {
		if row.Env != in.Env {
			return errs.Conflict("该环境由配置文件的 app.environments 声明，标识不可改")
		}
		if row.Scheme != in.Scheme || row.Host != in.Host || row.Port != in.Port {
			return errs.Conflict("该环境的地址由配置文件的 app.environments 决定，请在配置里改，重启后生效")
		}
	}
	if row.Env != in.Env {
		var n int64
		s.db.WithContext(ctx).Model(&model.SysEnvironment{}).
			Where("env = ? AND id <> ?", in.Env, id).Count(&n)
		if n > 0 {
			return errs.Conflict("该环境标识已存在")
		}
	}
	fields["status"] = statusOr(in.Status)
	if err := s.db.WithContext(ctx).Model(&model.SysEnvironment{}).
		Where("id = ?", id).Updates(fields).Error; err != nil {
		return err
	}
	return s.syncCurrent(ctx)
}

// Delete 删除环境。本环境不可删：它是当前部署的自我描述，删掉页头就没有名字了。
func (s *EnvironmentService) Delete(ctx context.Context, id string) error {
	var row model.SysEnvironment
	if err := s.db.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		return errs.NotFound("环境不存在")
	}
	if row.Current {
		return errs.Conflict("当前环境不能删除：它由 app.env 决定，换标识请改配置")
	}
	// 配置声明的条目删了也会在下次启动被同步回来，不如当场说清楚。
	if row.Source == model.EnvSourceConfig {
		return errs.Conflict("该环境由配置文件的 app.environments 声明，页面不能删除；去掉配置项后重启即可")
	}
	res := s.db.WithContext(ctx).Delete(&model.SysEnvironment{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("环境不存在")
	}
	return nil
}

// envDefaultName 按标识给默认展示名，未知标识直接用标识本身。
func envDefaultName(env string) string {
	if n, ok := defaultEnvNames[env]; ok {
		return n
	}
	return env
}

// envDefaultColor 按标识给默认配色，未知标识用品牌色。
func envDefaultColor(env string) string {
	if c, ok := defaultEnvColors[env]; ok {
		return c
	}
	return "#6366f1"
}

// statusOr 缺省视为启用：新增环境是为了跳转过去，默认停用没有意义。
func statusOr(v *int8) int8 {
	if v == nil {
		return model.StatusEnabled
	}
	return *v
}
