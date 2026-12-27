package modulekit

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
)

// 本文件是模块之间的公开契约：服务令牌 + 消费方接口 + 传输结构。
//
// 为什么集中在这里：模块之间只能通过 Provide / Need 通信，而令牌如果是
// 裸字符串、接口如果定义在提供方包内，消费方就必然 import 提供方——于是
// 「独立模块」退化成「编译期绑死」。把令牌与接口放在 modulekit，提供方
// 实现接口、消费方声明接口，两边互不 import，删掉任一方另一边都能编译。
//
// 两条约定：
//   - 令牌一律用本文件导出的常量，不在调用点写字符串（拼错即编译失败）。
//   - 接口只描述消费方真正用到的方法，按需最小化；提供方的完整 Service
//     不进入契约，避免契约随实现膨胀。

// Token 是服务供给的标识。使用常量而不是字符串，拼错会在编译期暴露。
type Token string

const (
	// ---- 平台自身提供的服务 ----
	// TokenGovServer 治理侧 HTTP 服务出口（由 bootstrap 供给）。
	TokenGovServer Token = "govserver"

	// ---- 模块提供的服务 ----
	// TokenAuth 认证服务（auth 模块提供）。
	TokenAuth Token = "auth"
	// TokenMenu 菜单服务（menu 模块提供）。
	TokenMenu Token = "menu"
	// TokenMessage 站内信服务（message 模块提供）。
	TokenMessage Token = "message"
	// TokenNotify 站内信通知契约（message 模块提供的 Notifier 适配器）。
	TokenNotify Token = "notify"
	// TokenMembership 会员服务（membership 模块提供）。
	TokenMembership Token = "membership"
	// TokenMemberGrant 会员发放契约（membership 模块提供的 Grantor 适配器）。
	TokenMemberGrant Token = "membergrant"
	// TokenConfigCenter 运行参数服务（configcenter 模块提供）。
	TokenConfigCenter Token = "configcenter"
	// TokenConfigRuntime 运行参数版本与重载契约（configcenter 模块提供的适配器）。
	TokenConfigRuntime Token = "configruntime"
	// TokenGovConfigStore 治理参数仓库（govconfig 模块提供）。
	TokenGovConfigStore Token = "configstore"
	// TokenConfigClient 配置中心客户端（configclient 模块提供）。
	TokenConfigClient Token = "configclient"
	// TokenGovSnapshots 治理快照订阅入口（bootstrap 提供，仅非网关形态）。
	TokenGovSnapshots Token = "govsnapshots"
	// TokenAPIKey 开放接口密钥服务（apikey 模块提供）。
	TokenAPIKey Token = "apikey"
	// TokenRegistry 服务注册表（registry 模块提供）。
	TokenRegistry Token = "registry"
	// TokenRoute 前端动态路由服务（route 模块提供）。
	TokenRoute Token = "route"
	// TokenRoutePolicy 路由策略解析器（routemanage 模块提供）。
	TokenRoutePolicy Token = "routepolicy"
	// TokenSessionAdmin 会话作废能力（auth 模块提供）。
	TokenSessionAdmin Token = "sessionadmin"
	// TokenFileStats 文件统计能力（file 模块提供，供工作台可选消费）。
	TokenFileStats Token = "filestats"
	// TokenAuditStats 审计/登录统计能力（audit 模块提供，供工作台可选消费）。
	TokenAuditStats Token = "auditstats"
	// TokenSysConfig 系统参数读取能力（system config 模块提供）。
	TokenSysConfig Token = "sysconfig"
)

// String 便于日志与错误信息里直接打印令牌。
func (t Token) String() string { return string(t) }

// MenuProvider 由菜单模块实现，供认证模块在个人资料里取菜单树与权限点。
// 返回的菜单是 model.Menu 的只读视图，消费方不得修改。
type MenuProvider interface {
	ForUser(ctx context.Context, userID string, super bool) ([]*model.Menu, []string, error)
}

// SessionAdmin 由认证模块实现，供用户模块在改密/重置时作废会话。
//
// 与中间件的 SessionValidator 是两个方向：那个回答「这个会话还有效吗」，
// 这个执行「让该用户的所有会话失效」。会话缓存必须与数据库状态一起失效，
// 因此这件事只能由持有缓存的一方做——消费方直接改 sessions 表会留下缓存，
// 表现为「密码已经重置，旧令牌还能用」。
type SessionAdmin interface {
	RevokeUserSessions(ctx context.Context, userID string) error
}

// Signer 由认证模块实现，供第三方登录模块复用登录签发逻辑。
// 令牌与用户视图类型放在 platform/authn，双方都能引用而不必互相导入。
type Signer interface {
	// SignIn 校验通过后签发令牌：写登录日志、建会话、发令牌。
	SignIn(ctx context.Context, user *model.User, meta authn.ClientMeta) (*authn.TokenPair, *authn.UserInfo, error)
	// ValidatePassword 校验明文密码是否满足当前安全策略。
	ValidatePassword(ctx context.Context, plain string) error
	// RefreshTTL 返回刷新令牌有效期，供写 Cookie 时使用。
	RefreshTTL() time.Duration
}

// ConfigRuntime 由配置中心实现，供集群模块读配置版本、触发重载。
// 只暴露集群真正用到的两件事：版本号做变化检测，重载做全集群同步。
type ConfigRuntime interface {
	Version(ctx context.Context) int64
	// Reload 重新读取覆盖表并热生效，返回生效项数（仅用于操作回执文案）。
	Reload(ctx context.Context) (applied int, err error)
}

// Notice 是一条站内信通知的内容，模块之间传递用。
// 字段是提供方 SendInput 的最小投影，不携带跨模块含义（如发送人）。
type Notice struct {
	Title   string
	Content string
	// Type 消息类型：notice / warning / success 等；留空按普通通知。
	Type string
	// Link 点击跳转的管理端路径。
	Link string
	// UserIDs 收件人；为空表示广播。
	UserIDs []string
}

// Notifier 由站内信模块实现，供其它模块发系统通知。
type Notifier interface {
	Notify(ctx context.Context, in Notice) error
}

// GrantInput 是会员发放的入参，模块之间传递用。
// 与 membership.GrantInput 字段一一对应，但去掉了 HTTP 绑定标签——
// 契约层不承担参数校验职责，校验在提供方做。
type GrantInput struct {
	LevelID   string
	Days      int
	Permanent bool
	ExpireAt  string
}

// Grantor 由会员模块实现，供订单类模块在同一事务里发放权益。
// tx 为 nil 时由提供方自建事务；消费方传事务是为了订单状态与权益同生共死。
type Grantor interface {
	GrantTx(ctx context.Context, tx *gorm.DB, userID string, in GrantInput) (*model.MembershipSnapshot, error)
}

// MembershipReader 由会员模块实现，供业务模块查询用户会员快照与单项权益。
// 只暴露两个只读方法；发会员走 Grantor，管理端写操作由 HTTP 接口负责。
type MembershipReader interface {
	OfUser(ctx context.Context, userID string) (*model.MembershipSnapshot, error)
	HasBenefit(ctx context.Context, userID, key string) (bool, error)
}

// SysConfigReader 由系统参数模块实现，供其它模块按配置键读取系统参数值。
// 只提供读取：写入入口只有参数配置 HTTP 接口，避免业务模块绕过校验。
type SysConfigReader interface {
	Get(ctx context.Context, key string) (string, bool)
}

// FileStats 由文件模块实现，供工作台展示文件总数；模块被裁剪时消费方按 0 展示。
type FileStats interface {
	CountFiles(ctx context.Context) (int64, error)
}

// AuditSummary 是工作台需要的审计/登录聚合视图，由 audit 模块按自己的表计算。
type AuditSummary struct {
	TodayLogins   int64
	LoginFailures int64
	TodayOps      int64
	// LoginByDay / OpsByDay 以 YYYY-MM-DD 为键，时间范围由消费方指定。
	LoginByDay map[string]int64
	OpsByDay   map[string]int64
	Recent     []*model.LoginLog
}

// AuditStats 由审计模块实现，供工作台查询统计，避免工作台直查审计表。
type AuditStats interface {
	DashboardSummary(ctx context.Context, from, todayStart, todayEnd time.Time) (AuditSummary, error)
}
