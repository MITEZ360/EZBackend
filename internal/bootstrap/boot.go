package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/govserver"
	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/database"
	"github.com/MITEZ360/tenon/internal/platform/datetime"
	"github.com/MITEZ360/tenon/internal/platform/idgen"
	"github.com/MITEZ360/tenon/internal/platform/lifecycle"
	"github.com/MITEZ360/tenon/internal/platform/logger"
	"github.com/MITEZ360/tenon/internal/platform/mailer"
	"github.com/MITEZ360/tenon/internal/platform/migrate"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/notify"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/internal/platform/storage"
	"github.com/MITEZ360/tenon/internal/router"
	"github.com/MITEZ360/tenon/pkg/event"
	"github.com/MITEZ360/tenon/pkg/telemetry"
)

// errGatewayOnly 表示"网关形态装配已完成，不需要后续阶段"。
// 它不是错误，只是提前结束的信号。
var errGatewayOnly = errors.New("网关形态已装配完成")

// boot 是一次启动过程的全部中间状态。
//
// 为什么用结构体而不是把每个阶段写成多返回值函数：装配的九个阶段之间共享
// 十来个对象（配置、日志、数据库、缓存、限流器、模块上下文…），逐个传参会
// 让每个签名都变成五行，调用处还得把结果拆出来再喂给下一个。结构体让阶段
// 之间靠字段交接，阶段内部只关心自己那一段。
//
// 字段按装配顺序排列，读下来就是启动顺序。
type boot struct {
	cfgPath string
	// product 是发行版代码（如 tenon-base），与前端产物清单里的 product 对应。
	// 为空表示调用方没有指定（测试、临时 go run），启动自检跳过产品名比对。
	product    string
	cfg        *config.Config
	lg         *zap.Logger
	instanceID string
	// stopWatch 停止配置文件监听；装配成功时移交给 App.closers，停机调用。
	stopWatch func()

	db              *gorm.DB
	migrationMode   string
	migrationRunner *migrate.Runner
	registry        *ModuleRegistry

	ch          cache.Cache
	limiter     cache.Limiter
	authLimiter cache.Limiter
	store       *storage.Manager
	mailer      mailer.Mailer
	bus         *event.Bus
	notify      *notify.Bus
	jwt         *authn.Manager
	captcha     *authn.Captcha
	authz       *authz.Loader

	mods      *modulekit.Context
	policyReg *routekit.Registry
	policyRes *routekit.Resolver
	govServer *govserver.Server
	// snapHub 把治理快照分发给订阅模块，由 assembleModules 创建、finalize 交给 App。
	snapHub *snapshotHub
	life    *lifecycle.State
	engine  *gin.Engine
	app     *App
}

// New 装配并返回应用实例。
//
// 装配顺序有硬约束，不能随意调整：
//  1. 配置 → 时区 → 日志：后面的所有组件都依赖日志，且日志轮转依赖时区；
//  2. 数据库先于模块解析：管理端保存的覆盖值（含 modules.enabled）存在库里，
//     不先读库就不知道这次要装配哪些模块；
//  3. 迁移先于种子：表结构不对时写入必然失败；
//  4. 模块 Setup 按依赖图顺序：被依赖的先 Provide 服务；
//  5. 引擎最后建：路由在模块挂载时才注册，鉴权审计要在装配收口处做。
func New(cfgPath string, product ...string) (*App, error) {
	b := &boot{cfgPath: cfgPath}
	if len(product) > 0 {
		b.product = product[0]
	}

	steps := []struct {
		name string
		run  func() error
	}{
		{"加载配置", b.loadConfig},
		{"初始化时间", b.initTime},
		{"初始化日志", b.initLogging},
		{"打开数据库", b.openDatabase},
		{"解析模块", b.resolveModules},
		{"校验前端产物", b.verifyFrontend},
		{"执行迁移", b.migrate},
		{"初始化基础设施", b.initInfra},
		{"装配模块", b.assembleModules},
		{"构建引擎", b.buildEngine},
		{"监听配置", b.startConfigWatch},
		{"收尾自检", b.finalize},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			// 网关形态在打开数据库之前就返回了，没有资源要释放。
			if errors.Is(err, errGatewayOnly) {
				return b.app, nil
			}
			// 失败时统一释放已打开的资源：原先每个失败分支各写一次 closeDB，
			// 漏掉一处就是连接泄漏（mailer 失败时只关了 store）。
			b.cleanup()
			if b.lg != nil {
				b.lg.Error("启动中断", zap.String("stage", s.name), zap.Error(err))
			}
			return nil, err
		}
	}
	return b.app, nil
}

// cleanup 幂等释放；装配失败与正常退出都会走它。
func (b *boot) cleanup() {
	if b.notify != nil {
		b.notify.Close()
		b.notify = nil
	}
	if b.stopWatch != nil {
		b.stopWatch()
		b.stopWatch = nil
	}
	if b.store != nil {
		_ = b.store.Close()
		b.store = nil
	}
	if b.db != nil {
		closeDB(b.db)
		b.db = nil
	}
}

// loadConfig 读取配置并切到发布模式。命令行或环境变量覆盖已在 config.Load 内完成。
func (b *boot) loadConfig() error {
	cfg, err := config.Load(b.cfgPath)
	if err != nil {
		return err
	}
	b.cfg = cfg
	if cfg.Server.Mode == "release" {
		gin.SetMode(gin.ReleaseMode)
	}
	return nil
}

// initTime 装配时区。
//
// 必须在任何时间相关组件（GORM、cron、日志轮转、备份）之前：这些组件会在
// 构造时读一次本地时区并缓存下来，之后再改时间就成了混用两套时区。
func (b *boot) initTime() error {
	return datetime.Configure(b.cfg.App.Timezone)
}

// initLogging 建立日志器并把进程级标识暴露给指标与链路。
func (b *boot) initLogging() error {
	// 实例标识只算一次：分别给日志与指标调用会生成两个不同的 UUID。
	b.instanceID = logInstanceID(b.cfg)
	lg, err := logger.New(logger.Options{
		Config: b.cfg.Log, Service: b.cfg.App.Name, Env: b.cfg.App.Env,
		Version:  b.cfg.App.Version,
		Instance: b.instanceID, Region: b.cfg.Runtime.Region, Zone: b.cfg.Runtime.Zone,
	})
	if err != nil {
		return fmt.Errorf("初始化日志失败: %w", err)
	}
	b.lg = lg
	zap.ReplaceGlobals(lg)
	telemetry.SetBuildInfo(b.cfg.App.Version, b.cfg.App.Env,
		b.cfg.Runtime.Region, b.cfg.Runtime.Zone, b.instanceID)
	// 敏感配置指纹：多实例部署时应完全一致，不一致会表现为跨实例 401 / 密文读不出。
	// 只暴露不阻断——滚动发布期间新旧实例短暂不同属正常。
	// 实例标识与拓扑已经由 Resource 字段固定输出（service.instance.id /
	// cloud.region / cloud.availability_zone），这里再带一遍会在同一行出现
	// 重复键；未配置机房时还会输出空串，污染索引。只补 Resource 里没有的指纹。
	// 发行版标识与配置文件路径写进结构化日志，而不是在 New 之前 fmt.Printf：
	// stdout 是采集端的输入流，任何一行非 JSON 都会让 filelog / ndjson 解析
	// 断在这里（或把横幅当成一条 body）。产品名同时用于与前端产物清单比对，
	// 运维核对"跑的是哪个产品"直接看这一行。
	fields := []zap.Field{
		zap.String("config_fingerprint", b.cfg.ConsistencyFingerprint()),
		zap.String("config_file", b.cfgPath),
	}
	if b.product != "" {
		fields = append(fields, zap.String("product", b.product))
	}
	lg.Info("运行标识", fields...)
	// 节点号把机房维度拼进哈希：多机房同名主机不能算出同一个雪花节点号。
	if err := idgen.Init(idgen.NodeFromSegments(b.cfg.Runtime.Region, b.cfg.Runtime.Zone)); err != nil {
		lg.Warn("雪花节点初始化失败，使用默认节点", zap.Error(err))
	}
	return nil
}

// openDatabase 打开数据库、接上标准指标、执行模块的早期动作。
//
// 网关形态在这里就返回了：它不加载数据库与业务模块，只做转发。
func (b *boot) openDatabase() error {
	// 网关形态不加载数据库与业务模块，只做转发，进一步压低资源占用。
	if strings.EqualFold(b.cfg.Micro.Mode, "gateway") {
		gw, err := newGateway(b.cfg, b.lg)
		if err != nil {
			return err
		}
		b.app = gw
		return errGatewayOnly
	}

	db, err := database.Open(b.cfg.DB, b.lg)
	if err != nil {
		return err
	}
	b.db = db
	// 数据库已就绪：把 db.system.name 与连接池接进标准指标。
	// 连接池用 Collector 现读，不做定时采样，值永远新鲜。
	telemetry.SetDBSystem(database.SemconvSystem(b.cfg.DB.ResolveDriver()))
	if sqlDB, err := db.DB(); err == nil {
		telemetry.RegisterDBPool(sqlDB)
	}
	for _, err := range modulekit.RunBootstrap(context.Background(), db) {
		b.lg.Warn("启动早期动作失败，继续使用配置文件", zap.Error(err))
	}
	// 早期动作可能改写了配置（覆盖值存在 runtime_config 表里）。
	b.cfg = config.Get()
	return nil
}

// resolveModules 解析启停白名单、补齐依赖、按依赖排序，未知模块 fail-fast。
func (b *boot) resolveModules() error {
	registry, err := resolveModules(b.cfg)
	if err != nil {
		return err
	}
	b.registry = registry
	b.lg.Info("业务模块已解析",
		zap.String("source", registry.Source),
		zap.Int("count", len(registry.Ordered)),
		zap.Strings("modules", registry.Ordered))
	return nil
}

// migrate 按配置的迁移模式建表，再补齐"重新启用的可选模块"缺失的表，最后播种。
func (b *boot) migrate() error {
	// 多副本同时启动时串行化迁移与种子，避免并发 DDL / 唯一键冲突。
	return database.WithMigrationLock(context.Background(), b.db, b.migrateLocked)
}

func (b *boot) migrateLocked() error {
	// versioned（默认）：按版本号执行，支持回滚与数据回填；
	// auto：沿用 AutoMigrate，只增不减，适合本地快速迭代；off：交给 CLI/CI 执行。
	b.migrationMode = b.cfg.Migration.ResolveMode()
	// 建表跟随模块开关：关闭的模块不建表。版本化迁移的 baseline 也用它，
	// 因此后续新增的模块专属迁移必须先用 HasTable 判空，否则关闭该模块后
	// 迁移会因目标表不存在而失败。
	switch b.migrationMode {
	case "auto":
		if err := database.Migrate(b.db, b.registry.scopeModels()...); err != nil {
			return err
		}
		b.lg.Info("数据库表结构已同步（AutoMigrate）")
	case "versioned":
		runner, err := migrate.New(b.db, b.cfg.Migration, b.cfg.DB.ResolveDriver(),
			b.lg, b.registry.scopeModels())
		if err != nil {
			return err
		}
		b.migrationRunner = runner
		applied, err := runner.Up(context.Background())
		if err != nil {
			return fmt.Errorf("数据库版本迁移失败: %w", err)
		}
		b.lg.Info("数据库版本迁移完成", zap.Int("applied", len(applied)))
		if st, e := runner.Status(context.Background()); e == nil {
			b.lg.Info("当前数据库版本",
				zap.Int64("current", st.Current), zap.Int64("latest", st.Latest))
		}
	default:
		b.lg.Info("已跳过数据库迁移（migration.mode=off）")
	}

	// 补齐可选模块缺失的表。
	// 版本化迁移是一次性的：模块先关闭后重新启用时，baseline 早已执行完毕，
	// 不会回头建表。这里只对「启用且表不存在」的可选模块做幂等建表，
	// 不碰底座表，也不修改已存在的表结构。
	if missing := missingModuleModels(b.db, b.registry); len(missing) > 0 {
		if err := database.Migrate(b.db, missing...); err != nil {
			return fmt.Errorf("补齐模块数据表失败: %w", err)
		}
		b.lg.Info("已补齐重新启用模块的数据表", zap.Int("tables", len(missing)))
	}

	if b.cfg.DB.Seed {
		return seed(b.db, b.lg, b.registry)
	}
	return nil
}

// initInfra 初始化与业务无关的基础设施：缓存、限流、存储、邮件、事件总线、认证组件。
func (b *boot) initInfra() error {
	ch, err := cache.NewForConfig(b.cfg, b.lg)
	if err != nil {
		return err
	}
	b.ch = ch
	b.limiter = cache.NewLimiter(ch, b.cfg.RateLimit.RPS, b.cfg.RateLimit.Burst)
	// 认证入口单独一个桶：全站额度挡不住撞库，压低全站又会误伤业务。
	b.authLimiter = cache.NewLimiter(ch, b.cfg.RateLimit.AuthRPS, b.cfg.RateLimit.AuthBurst)
	b.notify = notify.New(b.cfg.Redis, b.lg)

	store, err := storage.New(b.cfg.Storage, b.lg)
	if err != nil {
		return err
	}
	b.store = store
	// 未配置 mail.host 时返回 nil，不建立任何连接
	mail, err := mailer.New(b.cfg.Mail, b.lg)
	if err != nil {
		return err
	}
	b.mailer = mail

	b.bus = event.New(event.Options{
		QueueSize: 2048,
		Workers:   4,
		OnError: func(topic string, err any, _ []byte) {
			b.lg.Error("事件处理失败", zap.String("topic", topic), zap.Any("error", err))
		},
	})
	// 审计事件 → 业务指标；后续可在此扩展通知、外部同步等订阅者
	b.bus.Subscribe("audit.operation", func(_ context.Context, e event.Event) {
		op, ok := e.Data.(middleware.OperationEvent)
		if !ok {
			return
		}
		result := "success"
		if op.Status >= 400 {
			result = "failure"
		}
		middleware.ObserveBusiness(op.Module, result)
	})

	b.jwt = authn.NewManager(b.cfg.JWT)
	b.captcha = authn.NewCaptcha(ch)
	b.authz = authz.NewLoader(b.db, ch, b.lg)

	// 配置热更新的组件侧动作：限流桶速率、令牌有效期、日志级别。
	// 其余配置项由持有 cfg 指针的服务直接读取，config.Apply 已原地覆盖。
	lastRate := b.cfg.RateLimit
	config.OnChange(func(c *config.Config) {
		if c.RateLimit.RPS != lastRate.RPS || c.RateLimit.Burst != lastRate.Burst {
			b.limiter.SetRate(c.RateLimit.RPS, c.RateLimit.Burst)
		}
		if c.RateLimit.AuthRPS != lastRate.AuthRPS || c.RateLimit.AuthBurst != lastRate.AuthBurst {
			b.authLimiter.SetRate(c.RateLimit.AuthRPS, c.RateLimit.AuthBurst)
		}
		lastRate = c.RateLimit
		b.jwt.Update(c.JWT)
		if !logger.SetLevel(c.Log.Level) {
			b.lg.Warn("日志级别非法，保持原级别", zap.String("level", c.Log.Level))
		}
	})
	return nil
}

// assembleModules 依次装配模块并做依赖审计。
func (b *boot) assembleModules() error {
	// 模块装配上下文。engine 与 app 在装配末尾才就绪，闭包延迟解引用。
	b.mods = modulekit.NewContext(modulekit.Context{
		DB: b.db, Cache: b.ch, Limiter: b.limiter, Config: b.cfg, Log: b.lg, Events: b.bus, Notify: b.notify,
		Storage: b.store, Mailer: b.mailer, JWT: b.jwt, Captcha: b.captcha, Authz: b.authz,
		Migration: b.migrationRunner, MigrationMode: b.migrationMode,
		Instance: resolveInstanceID(b.cfg),
		Modules:  b.registry.Ordered,
		Product:  b.product,
		Restart:  func() { b.app.RequestRestart() },
		Routes: func() []modulekit.Route {
			if b.engine == nil {
				return nil
			}
			routes := b.engine.Routes()
			out := make([]modulekit.Route, 0, len(routes))
			for _, r := range routes {
				out = append(out, modulekit.Route{Method: r.Method, Path: r.Path, Name: r.Handler})
			}
			return out
		},
	})

	// 路由鉴权注册表：模块在挂载时把"接口 → 权限点"写进来，装配完成后
	// 既是审计依据（未声明即拒绝启动），也是路由管理页的事实来源。
	// 解析器在其上叠一层后台覆盖，鉴权中间件逐请求读它。
	b.policyReg = routekit.NewRegistry()
	b.policyRes = routekit.NewResolver(b.policyReg)
	b.mods.Policy = b.policyReg.Snapshot
	b.mods.Resolver = b.policyRes

	// 治理面控制服务先于模块创建：模块在 Setup 里通过 Lookup("govserver")
	// 取到它，数据变更后调用 Bump 广播新版本。
	b.govServer = govserver.New(b.db, b.cfg.Security.InternalToken, b.lg)
	b.govServer.SetNotifier(b.notify)
	b.mods.OnStart(func(ctx context.Context) error {
		cancel := b.govServer.StartNotify(ctx)
		b.mods.OnStop(cancel)
		return nil
	})
	b.mods.Provide(modulekit.TokenGovServer, b.govServer)

	// 治理快照广播中心：非网关形态的数据面只保留一条控制面订阅通道，
	// 需要读取配置分区的模块（configclient）通过它登记回调，不各建连接。
	b.snapHub = newSnapshotHub()
	b.mods.Provide(modulekit.TokenGovSnapshots, b.snapHub)

	// 依次装配模块。顺序由依赖图决定：被依赖的模块先 Setup 并 Provide 服务。
	for _, spec := range b.registry.specs {
		if spec.Setup == nil {
			continue
		}
		b.mods.SetModule(spec.Name)
		if err := spec.Setup(b.mods); err != nil {
			return fmt.Errorf("模块 %s 装配失败: %w", spec.Name, err)
		}
	}
	// 跨模块依赖注入：此时所有服务都已 Provide。
	if err := b.mods.RunAfter(); err != nil {
		return err
	}
	// 依赖审计：装配期索取的每个服务，其提供方必须在此模块的依赖闭包里。
	// 漏写 DependsOn 的组合，换个产品裁剪就会拿到 nil，因此在这里阻断。
	if problems := b.mods.AuditDeps(); len(problems) > 0 {
		return fmt.Errorf("模块依赖声明与服务索取不一致：\n  %s", strings.Join(problems, "\n  "))
	}
	// 把各模块注册的任务实现交给调度模块。
	b.mods.FlushJobs()
	return nil
}

// buildEngine 建 HTTP 引擎并做鉴权声明收口。
func (b *boot) buildEngine() error {
	b.life = lifecycle.New()
	b.engine = router.New(router.Deps{
		Cfg: b.cfg, Log: b.lg, DB: b.db, Cache: b.ch, Limiter: b.limiter,
		AuthLimiter: b.authLimiter, Storage: b.store,
		JWT: b.jwt, Authz: b.authz, Modules: b.mods, Gov: b.govServer, Life: b.life,
		Resolver: b.policyRes,
	})

	// 装配收口：任何绕过 routekit 直接挂在 /api/ 下的路由都视为漏配鉴权，
	// 直接阻断启动。宁可起不来，也不要带着一个没人知道权限的接口上线。
	if missing := b.policyReg.Audit(b.engine.Routes()); len(missing) > 0 {
		return fmt.Errorf("以下接口未声明鉴权策略: %s", strings.Join(missing, ", "))
	}
	stats := b.policyReg.Stats()
	b.lg.Info("路由鉴权声明已汇总",
		zap.Int("权限点", stats[routekit.KindPerm]),
		zap.Int("登录即可", stats[routekit.KindSelf]),
		zap.Int("公开", stats[routekit.KindPublic]),
		zap.Int("匿名", stats[routekit.KindAnon]),
		zap.Int("仅密钥", stats[routekit.KindAPIKey]),
		zap.Int("后台覆盖", b.policyRes.Count()))
	// 覆盖表在模块启动时载入，这里再同步一次：模块 Setup 可能早于引擎装配，
	// 那时路由还没注册，Fixed 校验拿不到声明。
	if applier, ok := b.mods.Lookup(modulekit.TokenRoutePolicy).(interface{ Resync() error }); ok {
		if err := applier.Resync(); err != nil {
			b.lg.Warn("策略覆盖重新载入失败", zap.Error(err))
		}
	}
	return nil
}

// startConfigWatch 启动配置文件监听：文件变更后重新解析并触发 OnChange（docs/config.md §13）。
//
// 放在「构建引擎」之后而不是 loadConfig 里：监听 goroutine 里的 fsnotify 会读
// time.Local，而 initTime 要改写它，先起监听就是数据竞争；放到这里两件事都已完成，
// 各模块的 OnChange 回调也都注册好了。网关形态在「构建引擎」就提前返回，不监听
// 文件：它不装配业务模块，没有需要热生效的回调。
func (b *boot) startConfigWatch() error {
	b.stopWatch = config.Watch()
	return nil
}

// finalize 构造 App、同步启用模块集、跑启动自检。
func (b *boot) finalize() error {
	b.app = &App{
		Cfg: b.cfg, Log: b.lg, DB: b.db, Cache: b.ch, Limiter: b.limiter,
		Storage: b.store, Mailer: b.mailer, Engine: b.engine,
		restartCh: make(chan struct{}, 1), Events: b.bus,
		Instance: resolveInstanceID(b.cfg), Started: time.Now(),
		Modules: b.registry.asSet(), mods: b.mods, Life: b.life,
		snapHub: b.snapHub,
	}
	if b.stopWatch != nil {
		// 停机时由 App.Shutdown 关闭监听；移交后 boot 不再持有。
		b.app.closers = append(b.app.closers, b.stopWatch)
		b.stopWatch = nil
	}
	if b.notify != nil {
		nb := b.notify
		b.app.closers = append(b.app.closers, nb.Close)
	}

	// 配置中心需要知道实际启用的集合（含依赖补齐），供管理端区分
	// 「配置值」与「当前运行」。
	if r, ok := b.mods.Lookup(modulekit.TokenConfigCenter).(interface {
		SetActiveModules([]string, string)
	}); ok {
		r.SetActiveModules(b.registry.Ordered, b.registry.Source)
	}

	// 启动自检：关键依赖（数据库/缓存/存储）不可用时直接 fail-fast；
	// 迁移版本落后、种子为空等只告警不阻断。报告挂在 App 上便于测试断言。
	report, err := runSelfChecks(context.Background(), selfCheckDeps{
		DB: b.db, Cache: b.ch, Storage: b.store,
		MigrationRunner: b.migrationRunner, MigrationMode: b.migrationMode,
		SeedEnabled: b.cfg.DB.Seed,
	}, b.lg)
	if err != nil {
		return err
	}
	b.app.SelfCheck = report
	if err := b.app.checkStateless(); err != nil {
		return err
	}
	b.app.server = newServer(b.cfg, b.engine)
	b.app.startGovClient()
	b.app.logRuntime()
	return nil
}
