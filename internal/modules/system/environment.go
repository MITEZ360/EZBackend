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

// EnsureCurrent 保证「本环境」在清单里存在且唯一，并把地址对齐到部署事实。
//
// 本环境的地址不是运营数据，而是这套部署的事实：
//
//   - 协议：配了 server.tls_cert / tls_key 就是 https，否则 http；
//   - 端口：server.port，也就是进程实际监听的那个；
//   - 主机：本机网卡上的地址，允许管理员在页面上改成对外域名或另一块网卡。
//
// 所以每次启动都强制对齐协议与端口（页面改不了），主机名只在一个条件下自动
// 跟进：这条记录的主机是启动时探测填进去的（Source=auto）、管理员没碰过。
// 机器换网段后页头入口自动跟着走；一旦手填过（Source=ui）就不再覆盖——手填
// 的可能是域名或负载均衡地址，猜不回来。
//
// 身份来自 app.env 而不是数据库里的某条标记：同一份二进制换配置就是另一套
// 环境，让运维在页面上勾选「我是谁」必然出错。
func (s *EnvironmentService) EnsureCurrent(ctx context.Context) error {
	env := s.ownEnv()
	scheme, port := s.ownEndpoint()
	var row model.SysEnvironment
	// Unscoped：本环境可能被当作普通条目删过（换过 app.env 再改回来），
	// 这里要认出那条软删除记录并恢复，而不是撞唯一索引后启动失败。
	err := s.db.WithContext(ctx).Unscoped().Where("env = ?", env).First(&row).Error
	switch {
	case err == nil:
		updates := map[string]any{}
		if row.DeletedAt.Valid {
			updates["deleted_at"] = nil
		}
		if !s.cfg.Server.TrustProxy {
			if row.Scheme != scheme {
				updates["scheme"] = scheme
			}
			if row.Port != port {
				updates["port"] = port
			}
		} else if row.Port == 0 {
			// 有网关时端口是页面填的对外入口，只在空着时给个默认值。
			updates["port"] = port
			updates["scheme"] = scheme
		}
		// 旧版本把地址写在配置里（source=config），现在地址归管理员所有。
		if row.Source == model.EnvSourceConfig {
			updates["source"] = model.EnvSourceUI
		}
		if ip := localIP(); ip != "" && (row.Host == "" || (row.Source == model.EnvSourceAuto && row.Host != ip)) {
			updates["host"] = ip
			updates["source"] = model.EnvSourceAuto
		}
		if len(updates) > 0 {
			if err := s.db.WithContext(ctx).Unscoped().Model(&model.SysEnvironment{}).
				Where("id = ?", row.ID).Updates(updates).Error; err != nil {
				return err
			}
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
		host := localIP()
		source := model.EnvSourceAuto
		if host == "" {
			// 探测不到（容器里没有网卡 / 全是不常见地址）就留空，让管理员填。
			source = model.EnvSourceUI
		}
		row = model.SysEnvironment{
			Name:   envDefaultName(env),
			Env:    env,
			Scheme: scheme,
			Host:   host,
			Port:   port,
			Color:  envDefaultColor(env),
			Source: source,
			Status: model.StatusEnabled,
		}
		if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}
	default:
		return err
	}
	// 旧版本把地址声明在配置里，来源标成 config。现在地址一律归页面，残留值
	// 归一成 ui（对非本环境条目同样适用：配置不再声明它们，也就没有"只读"一说）。
	if err := s.db.WithContext(ctx).Model(&model.SysEnvironment{}).
		Where("source = ?", model.EnvSourceConfig).
		Update("source", model.EnvSourceUI).Error; err != nil {
		return err
	}
	return s.syncCurrent(ctx)
}

// ownEnv 是 app.env 归一后的本环境标识，缺省 dev。
func (s *EnvironmentService) ownEnv() string {
	if env := strings.TrimSpace(s.cfg.App.Env); env != "" {
		return strings.ToLower(env)
	}
	return "dev"
}

// ownEndpoint 返回本进程对外暴露的协议与端口。
//
// 这是部署事实，不是运营配置：页面改它只会让页头入口指向一个不存在的地址。
func (s *EnvironmentService) ownEndpoint() (scheme string, port int) {
	scheme = "http"
	if strings.TrimSpace(s.cfg.Server.TLSCert) != "" && strings.TrimSpace(s.cfg.Server.TLSKey) != "" {
		scheme = "https"
	}
	return scheme, s.cfg.Server.Port
}

// syncCurrent 把 current 标记收敛到 app.env 指向的那一条。
//
// 分两条语句而不是一条 CASE 表达式：布尔值与标识的比较在各家方言里的写法
// 不同（SQLite 用 =1、PostgreSQL 用 IS TRUE），拆开就没有方言差异。
func (s *EnvironmentService) syncCurrent(ctx context.Context) error {
	env := s.ownEnv()
	if err := s.db.WithContext(ctx).Model(&model.SysEnvironment{}).
		Where("current = ?", true).Update("current", false).Error; err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&model.SysEnvironment{}).
		Where("env = ?", env).Update("current", true).Error
}

// EnvironmentView 是返回给前端的展示结构，多了拼好的跳转地址。
type EnvironmentView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Env     string `json:"env"`
	Scheme  string `json:"scheme"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	URL     string `json:"url"`
	Color   string `json:"color"`
	Current bool   `json:"current"`
	// AddressLocked 本环境的协议/端口是否由部署决定、页面不可改。
	// 只在「当前环境且没有前置网关」时为 true：有网关时进程端口≠对外端口，
	// 必须允许页面覆盖成对外入口。
	AddressLocked bool      `json:"addressLocked"`
	Source        string    `json:"source"`
	Sort          int       `json:"sort"`
	Status        int8      `json:"status"`
	Remark        string    `json:"remark,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

func (s *EnvironmentService) viewOf(e *model.SysEnvironment) EnvironmentView {
	src := e.Source
	if src == "" {
		src = model.EnvSourceUI
	}
	return EnvironmentView{
		ID: e.ID, Name: e.Name, Env: e.Env, Scheme: e.Scheme, Host: e.Host, Port: e.Port,
		URL: BuildEnvURL(e.Scheme, e.Host, e.Port), Color: e.Color, Current: e.Current,
		AddressLocked: e.Current && !s.cfg.Server.TrustProxy,
		Source:        src, Sort: e.Sort, Status: e.Status, Remark: e.Remark, CreatedAt: e.CreatedAt,
	}
}

// addressLocked 判断某条记录的协议/端口是否由部署决定。
func (s *EnvironmentService) addressLocked(row *model.SysEnvironment) bool {
	return row.Current && !s.cfg.Server.TrustProxy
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
		out = append(out, s.viewOf(&rows[i]))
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
		out = append(out, s.viewOf(&rows[i]))
	}
	return out, nil
}

// EnvPublic 是公开接口返回的本环境信息：登录页与控制台页头都要用。
type EnvPublic struct {
	Name     string `json:"name"`
	Env      string `json:"env"`
	Color    string `json:"color"`
	SiteName string `json:"siteName"`
	// Icon 是站点图标地址（app.icon）；空串表示使用默认图标。
	Icon    string `json:"icon"`
	Version string `json:"version"`
}

// currentConfig 读取最新配置快照：配置中心热更新 app.icon/app.name 后，
// 环境公开接口仍下发最新值，而不是构造服务时捕获的旧指针。
func (s *EnvironmentService) currentConfig() *config.Config {
	if c := config.Get(); c != nil {
		return c
	}
	return s.cfg
}

// siteName 取参数配置中的站点名称（sys_config.site.name）；未配置或为空时
// 回落到平台配置的 app.name，保证升级前后品牌名不会突然变空。
func (s *EnvironmentService) siteName(ctx context.Context) string {
	var row struct{ Value string }
	err := s.db.WithContext(ctx).Raw(
		"SELECT value FROM sys_config WHERE config_key = ? AND deleted_at IS NULL LIMIT 1",
		"site.name").Scan(&row).Error
	if err == nil {
		if v := strings.TrimSpace(row.Value); v != "" {
			return v
		}
	}
	return strings.TrimSpace(s.currentConfig().App.Name)
}

// Public 返回本环境标识（无需登录）。
//
// 只暴露自己的名称/配色，不下发环境清单：清单里是内网 IP 与端口，
// 匿名可见等于把拓扑图挂在公网上。
//
// SiteName 是管理端页面标题与登录页/侧栏品牌名的来源：优先取「参数配置」
// 的 site.name，而不是写死在代码或前端产物里。
func (s *EnvironmentService) Public(ctx context.Context) (*EnvPublic, error) {
	env := s.ownEnv()
	var row model.SysEnvironment
	cfg := s.currentConfig()
	out := &EnvPublic{Env: env, Name: envDefaultName(env), Color: envDefaultColor(env),
		SiteName: s.siteName(ctx), Icon: cfg.App.Icon, Version: cfg.App.Version}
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
//
// 同标识的记录若曾被删除，这里按「恢复」处理而不是再插一条：软删除记录
// 还占着 env 的唯一索引，硬插必然失败；而「删掉再添回来」是运维的常规动作，
// 让它顺手完成比报一个约束错误友好。
func (s *EnvironmentService) Create(ctx context.Context, in *EnvironmentInput) (*EnvironmentView, error) {
	if _, err := in.normalize(); err != nil {
		return nil, err
	}
	// 新增的若正是本环境（从空库起、先建了别的再补自己），协议与端口以部署
	// 事实为准，页面填什么都不算数。
	if in.Env == s.ownEnv() {
		in.Scheme, in.Port = s.ownEndpoint()
	}
	fields := map[string]any{
		"name": in.Name, "scheme": in.Scheme, "host": in.Host,
		"port": in.Port, "color": in.Color, "sort": in.Sort, "remark": in.Remark,
		"source": model.EnvSourceUI, "status": statusOr(in.Status),
	}
	var prev model.SysEnvironment
	err := s.db.WithContext(ctx).Unscoped().Where("env = ?", in.Env).First(&prev).Error
	switch {
	case err == nil && !prev.DeletedAt.Valid:
		return nil, errs.Conflict("该环境标识已存在")
	case err == nil:
		fields["deleted_at"] = nil
		if err := s.db.WithContext(ctx).Unscoped().Model(&model.SysEnvironment{}).
			Where("id = ?", prev.ID).Updates(fields).Error; err != nil {
			return nil, err
		}
		if err := s.syncCurrent(ctx); err != nil {
			return nil, err
		}
		var row model.SysEnvironment
		if err := s.db.WithContext(ctx).First(&row, "id = ?", prev.ID).Error; err != nil {
			return nil, err
		}
		v := s.viewOf(&row)
		return &v, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
	default:
		return nil, err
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
	v := s.viewOf(row)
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
	// 本环境的协议与端口是部署事实（由 server 决定），页面改不了。
	// 报错而不是静默丢弃——改完点保存、下次启动又变回去，更难排查。
	if row.Current && row.Env != in.Env {
		return errs.Conflict("本环境的标识由 app.env 决定，页面不可改")
	}
	// 没有前置网关时，协议与端口就是进程实际监听的那个值，页面改了只会让
	// 页头入口指向不存在的地址；有网关（server.trust_proxy）时对外入口
	// 与进程监听不是一回事，必须允许覆盖。
	if s.addressLocked(&row) {
		scheme, port := s.ownEndpoint()
		if in.Scheme != scheme {
			return errs.Conflict("本环境的协议由 server.tls_cert / tls_key 决定，页面不可改")
		}
		if in.Port != port {
			return errs.Conflict("本环境的端口由 server.port 决定，页面不可改")
		}
	}
	// 手改过主机名就不再自动跟进本机 IP：填的可能是域名或另一块网卡的地址。
	if row.Current && in.Host != row.Host {
		fields["source"] = model.EnvSourceUI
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

// Delete 删除环境。只有本环境不可删：它是当前部署的自我描述，删掉页头就没有
// 名字了，换标识请改 app.env。
//
// 删除写的是软删除标记（model.Base 自带 DeletedAt），想恢复就按同一标识重新
// 新增一条——Create 会认出墓碑并复用原记录，不会撞唯一索引。
func (s *EnvironmentService) Delete(ctx context.Context, id string) error {
	var row model.SysEnvironment
	if err := s.db.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		return errs.NotFound("环境不存在")
	}
	if row.Current {
		return errs.Conflict("当前环境不能删除：它由 app.env 决定，换标识请改配置")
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
