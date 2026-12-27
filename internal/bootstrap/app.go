// Package bootstrap 负责应用装配：配置、日志、数据库、缓存、服务、路由与生命周期。
//
// 本包不认识任何具体业务模块：模块清单来自 modulekit 的注册结果（由
// internal/distribution 的导入决定），装配动作由各模块的 Setup 完成。
// 加一个模块不需要改这里的任何代码。
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"github.com/MITEZ360/tenon/internal/micro"
	"github.com/MITEZ360/tenon/internal/middleware"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/lifecycle"
	"github.com/MITEZ360/tenon/internal/platform/mailer"
	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/internal/platform/storage"
	"github.com/MITEZ360/tenon/internal/router"
	"github.com/MITEZ360/tenon/pkg/discovery"
	"github.com/MITEZ360/tenon/pkg/event"
	"github.com/MITEZ360/tenon/pkg/gov"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// App 是应用容器。
type App struct {
	Cfg       *config.Config
	Log       *zap.Logger
	DB        *gorm.DB
	Cache     cache.Cache
	Limiter   cache.Limiter
	Storage   *storage.Manager
	Mailer    mailer.Mailer
	Engine    *gin.Engine
	Events    *event.Bus
	Gateway   *micro.Gateway
	Instance  string
	Started   time.Time
	SelfCheck *SelfCheckReport

	// Modules 记录本次启动启用的模块，供管理端与自检展示。
	Modules map[string]bool
	// mods 是模块装配上下文：启动与停机回调都由模块自己注册。
	mods *modulekit.Context

	server    *http.Server
	restartCh chan struct{}
	// bg 是后台订阅（治理快照轮询 / SSE）的生命周期上下文。
	// 不给它一个可取消的 ctx，Shutdown 就只能看着 goroutine 和长连接留在那儿：
	// 进程退出时看不出来，但测试里控制面的 httptest 会因为挂着的 SSE 关不掉。
	bg     context.Context
	stopBg context.CancelFunc
	// closers 是装配期创建、停机期必须显式释放的资源（服务发现等）。
	closers []func()

	// Life 记录进程是否在排空、手上还有多少在途请求，停机顺序依赖它。
	Life *lifecycle.State
	// govCli 是数据面订阅控制面的客户端，停机第一步用它自我摘流。
	govCli *gov.Client
	// snapHub 把治理快照分发给订阅模块（仅非网关形态）。
	snapHub *snapshotHub
}

// RequestRestart 由管理端运维接口调用，触发进程原地重启。
func (a *App) RequestRestart() {
	if a == nil || a.restartCh == nil {
		return
	}
	select {
	case a.restartCh <- struct{}{}:
	default: // 已有重启请求在处理中
	}
}

// New 装配应用。

// logInstanceHostNamespace 是语义约定为「把固有 ID 转成 service.instance.id」
// 指定的 UUID v5 命名空间，取值来自 OTel resource service 文档。
var logInstanceHostNamespace = uuid.MustParse("4d63009a-8d0f-11ee-aad7-4c796ed8e320")

// logInstanceID 生成 service.instance.id。
//
// 语义约定要求：service.namespace + service.name + service.instance.id 三元组
// 全局唯一，推荐 UUID v4；若部署方给了固有 ID（如宿主机名），SHOULD 用它派生
// UUID v5。所以配置了 runtime.instance_id 时派生，未配置时每进程一个 v4。
//
// 与 resolveInstanceID 分开：那个给治理面自注册用，要求跨重启稳定，
// 否则服务目录会留下永不心跳的僵尸实例；日志的实例标识没有这个约束。
func logInstanceID(cfg *config.Config) string {
	if id := strings.TrimSpace(cfg.Runtime.InstanceID); id != "" {
		return uuid.NewSHA1(logInstanceHostNamespace, []byte(id)).String()
	}
	return uuid.NewString()
}

// resolveInstanceID 返回实例标识：优先使用配置，否则用 hostname-pid，
// 便于在日志聚合与多实例排障时区分请求来自哪个进程。
func resolveInstanceID(cfg *config.Config) string {
	if id := strings.TrimSpace(cfg.Runtime.InstanceID); id != "" {
		return id
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "tenon"
	}
	return fmt.Sprintf("%s-%d", host, os.Getpid())
}

// govServiceName 返回数据面在服务目录里的名字（解析规则见 config.GovServiceName）。
func govServiceName(cfg *config.Config) string {
	return cfg.GovServiceName()
}

// announceOf 组装数据面自注册参数。
//
// 实例标识取 host:port 而不是 hostname-pid：注册信息要跨重启保持稳定，
// 否则每次重启都会在服务目录里留下一条再也不会心跳的僵尸实例。
func announceOf(cfg *config.Config) *gov.AnnounceConfig {
	if !cfg.Gov.Announce || cfg.Server.Port <= 0 {
		return nil
	}
	host := strings.TrimSpace(cfg.Gov.AdvertiseAddr)
	if host == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			host = h
		} else {
			host = "127.0.0.1"
		}
	}
	return &gov.AnnounceConfig{
		Service:    govServiceName(cfg),
		InstanceID: fmt.Sprintf("%s:%d", host, cfg.Server.Port),
		Host:       host,
		Port:       cfg.Server.Port,
		Version:    cfg.App.Version,
		Zone:       cfg.Cluster.Name,
		Labels:     map[string]string{"mode": cfg.Micro.Mode},
	}
}

// newGovClient 为数据面装配治理客户端。
//
// 网关、单体与领域服务走同一套客户端：订阅快照（用于回报配置版本），按
// gov.announce 自注册与心跳，停机时由 App.Shutdown 调 Drain 摘流。
// gov.enabled=false 或未配置 control_url 时返回 nil（纯静态形态）。
func newGovClient(cfg *config.Config, lg *zap.Logger, onApply func(*gov.Snapshot)) *gov.Client {
	if !cfg.Gov.Enabled || strings.TrimSpace(cfg.Gov.ControlURL) == "" {
		return nil
	}
	parts := cfg.Gov.SnapshotParts
	if len(parts) == 0 && strings.EqualFold(cfg.Micro.Mode, "gateway") {
		// 网关处于 DMZ 边缘，只订阅转发所需的路由与实例分区，不接触业务配置。
		parts = []string{gov.PartRoute, gov.PartRegistry}
	}
	return gov.NewClient(gov.ClientConfig{
		BaseURL:      cfg.Gov.ControlURL,
		Token:        cfg.Security.InternalToken,
		InstanceID:   resolveInstanceID(cfg),
		Service:      govServiceName(cfg),
		PollInterval: cfg.Gov.PollInterval,
		SnapshotFile: cfg.Gov.SnapshotFile,
		Parts:        parts,
		OnApply:      onApply,
		Announce:     announceOf(cfg),
		Logger:       lg,
	})
}

// startGovClient 启动非网关形态的治理面接入：订阅快照以回报配置版本、按
// gov.announce 自注册心跳，停机由 Shutdown 里的 drainFromControlPlane 摘流。
// 未配置 control_url 时什么都不做（纯静态形态）。
func (a *App) startGovClient() {
	var onApply func(*gov.Snapshot)
	if a.snapHub != nil {
		onApply = a.snapHub.publish
	}
	gc := newGovClient(a.Cfg, a.Log, onApply)
	if gc == nil {
		return
	}
	a.bg, a.stopBg = context.WithCancel(context.Background())
	gc.Start(a.bg)
	// 首次拉取失败但本地快照存在时，gov.Client 不会触发 OnApply；补发一次
	// 让订阅模块（configclient）能用本地快照里的配置启动。
	if a.snapHub != nil {
		if snap := gc.Snapshot(); snap != nil {
			a.snapHub.publish(snap)
		}
	}
	a.govCli = gc
	a.Log.Info("治理面接入已启动",
		zap.String("control", a.Cfg.Gov.ControlURL),
		zap.String("service", govServiceName(a.Cfg)),
		zap.Bool("announce", a.Cfg.Gov.Announce),
		zap.Duration("poll", a.Cfg.Gov.PollInterval),
		zap.String("snapshot", a.Cfg.Gov.SnapshotFile))
}

// Run 启动服务并阻塞，收到信号后优雅停机。
func (a *App) Run() error {
	// 后台循环（调度器、集群心跳）由模块在装配时注册，模块被裁掉时不存在。
	// 网关形态没有模块上下文，启动与停机回调都直接跳过。
	if a.mods != nil {
		for _, err := range a.mods.Start(context.Background()) {
			a.Log.Warn("模块启动回调失败", zap.Error(err))
		}
	}

	errCh := make(chan error, 1)
	go func() {
		fields := []zap.Field{
			zap.String("addr", a.server.Addr),
			zap.String("env", a.Cfg.App.Env),
			zap.String("mode", a.Mode()),
			zap.Int("routes", len(a.Engine.Routes())),
		}
		if a.DB != nil {
			fields = append(fields, zap.String("db", a.Cfg.DB.ResolveDriver()))
		}
		if a.Storage != nil {
			fields = append(fields, zap.String("storage", a.Storage.Kind()))
		}
		if a.Cache != nil {
			fields = append(fields, zap.String("cache", a.Cache.Kind()))
		}
		a.Log.Info("服务已启动", fields...)
		if a.Cfg.Server.TLSCert != "" && a.Cfg.Server.TLSKey != "" {
			errCh <- a.server.ListenAndServeTLS(a.Cfg.Server.TLSCert, a.Cfg.Server.TLSKey)
			return
		}
		errCh <- a.server.ListenAndServe()
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	defer signal.Stop(sigCh)

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case sig := <-sigCh:
		a.Log.Info("收到退出信号，开始优雅停机", zap.String("signal", sig.String()))
		// 摘流等待与在途排空是两段时间，预算要相加：
		// 用同一个 deadline 会让排空预算被摘流吃掉，长请求直接被打断。
		ctx, cancel := context.WithTimeout(context.Background(),
			a.Cfg.Server.ShutdownTimeout+a.Cfg.Gov.DrainDelay+2*time.Second)
		defer cancel()
		return a.Shutdown(ctx)
	case <-a.restartCh:
		a.Log.Info("管理端触发重启，正在重新执行进程")
		ctx, cancel := context.WithTimeout(context.Background(),
			a.Cfg.Server.ShutdownTimeout+a.Cfg.Gov.DrainDelay+2*time.Second)
		if err := a.Shutdown(ctx); err != nil {
			a.Log.Warn("重启前优雅停机异常", zap.Error(err))
		}
		cancel()
		if err := execSelf(); err != nil {
			a.Log.Error("自重启失败", zap.Error(err))
			return err
		}
		return nil
	}
}

// Shutdown 依次停止接入、排空在途、停止后台循环并释放资源。
//
// 顺序是这套机制的核心，四步不能换位：
//  1. 标记排空：就绪探针开始回 503，外部负载均衡据此把本机摘掉；
//  2. 通知控制面把本实例置为 draining，并等实例表传播到各数据面；
//  3. 关闭监听并等在途请求结束——此时不会再有新请求进来，
//     已有的连接可以安静地把活干完；
//  4. 停后台循环、关连接池。
//
// 反过来做（先关监听再摘流）的话，控制面还没来得及把新实例表推下去，
// 传播窗口里的请求就打到已经没人接的端口上了——表现是每次发布都有几十
// 秒的零星 502，且只在真正部署时出现，测试环境永远复现不了。
func (a *App) Shutdown(ctx context.Context) error {
	var err error
	if a.Life != nil {
		a.Life.BeginDrain()
	}
	if a.govCli != nil {
		a.drainFromControlPlane(ctx)
	}
	if a.server != nil {
		err = a.server.Shutdown(ctx)
	}
	// 再停后台订阅：治理快照的轮询与 SSE 长连接都挂在它上面，
	// 不取消就会留下一条永远不关的 HTTP 连接（以及一个不断拉取的 goroutine）。
	if a.stopBg != nil {
		a.stopBg()
	}
	// 停后台循环，避免重启过程中又领到新指令。
	if a.mods != nil {
		a.mods.Stop()
	}
	if a.Events != nil {
		a.Events.Close()
	}
	if a.Storage != nil {
		_ = a.Storage.Close()
	}
	if a.Cache != nil {
		_ = a.Cache.Close()
	}
	if a.DB != nil {
		if sqlDB, e := a.DB.DB(); e == nil {
			_ = sqlDB.Close()
		}
	}
	for _, close := range a.closers {
		close()
	}
	a.Log.Info("服务已退出")
	_ = a.Log.Sync()
	return err
}

// drainFromControlPlane 通知控制面把本实例摘除，并等实例表传播到位。
//
// 摘流本身要快：控制面不可达时最多等两秒，失败只记一条日志继续停机。
// 卡在这里不动比带着一段失败窗口退出更糟——进程退不掉，运维就只能
// kill -9，那才真的会切断在途请求。
func (a *App) drainFromControlPlane(ctx context.Context) {
	delay := a.Cfg.Gov.DrainDelay
	dctx, cancel := context.WithTimeout(ctx, delay+2*time.Second)
	defer cancel()
	if err := a.govCli.Drain(dctx, delay); err != nil {
		a.Log.Warn("停机前摘流失败，继续关闭", zap.Error(err))
		return
	}
	a.Log.Info("已从服务目录摘流，等待实例表传播", zap.Duration("delay", delay))
}

// Mode 返回当前运行形态：mono / gateway / service。
func (a *App) Mode() string {
	m := strings.ToLower(strings.TrimSpace(a.Cfg.Micro.Mode))
	if m == "" {
		return "mono"
	}
	return m
}

// newGateway 装配网关形态：无数据库、无业务模块、无定时任务。
func newGateway(cfg *config.Config, lg *zap.Logger) (*App, error) {
	reg, err := discovery.New(cfg.Micro.Registry.Type, cfg.Micro.Registry.Endpoints,
		cfg.Micro.Registry.DNSSuffix, cfg.Micro.Registry.Interval)
	if err != nil {
		return nil, fmt.Errorf("初始化服务发现失败: %w", err)
	}
	// 网关至少要有一个路由来源：静态规则，或者治理面订阅。
	// 两者都没有时启动即失败，而不是起一个全 404 的进程让人猜。
	govSubscribed := cfg.Gov.Enabled && strings.TrimSpace(cfg.Gov.ControlURL) != ""
	if len(cfg.Micro.Routes) == 0 && !govSubscribed {
		_ = reg.Close()
		return nil, errors.New("网关模式需要 micro.routes 静态规则或 gov 治理订阅，二者至少一个")
	}
	gw, err := micro.New(cfg.Micro, reg, cfg.Security.InternalToken, cfg.App.Name, lg)
	if err != nil {
		_ = reg.Close()
		return nil, err
	}
	life := lifecycle.New()
	deps := router.Deps{Cfg: cfg, Log: lg, Gateway: gw, Life: life}
	bg, stopBg := context.WithCancel(context.Background())

	// 数据面订阅控制面快照。控制面地址为空时保持纯静态路由，
	// 这样只有 config.gateway.yaml 也能跑起来。
	var govClient *gov.Client
	if govClient = newGovClient(cfg, lg, func(s *gov.Snapshot) { _ = gw.ApplySnapshot(s) }); govClient != nil {
		govClient.Start(bg)
		deps.GovReload = govClient.Reload
		lg.Info("治理快照订阅已启动",
			zap.String("control", cfg.Gov.ControlURL),
			zap.Duration("poll", cfg.Gov.PollInterval),
			zap.String("snapshot", cfg.Gov.SnapshotFile))
		if announce := announceOf(cfg); announce != nil {
			lg.Info("数据面自注册已启用",
				zap.String("service", announce.Service), zap.String("instance", announce.InstanceID),
				zap.String("addr", fmt.Sprintf("%s:%d", announce.Host, announce.Port)))
		}
	}

	engine := router.New(deps)
	// 配置文件改动后自动重建静态路由/注册表/超时重试，改规则或后端地址不用重启。
	// 注册表按新配置重建；校验失败保留旧网关状态并关闭新建的注册表。
	cancelHot := config.OnChange(func(c *config.Config) {
		next, err := discovery.New(c.Micro.Registry.Type, c.Micro.Registry.Endpoints,
			c.Micro.Registry.DNSSuffix, c.Micro.Registry.Interval)
		if err != nil {
			lg.Warn("网关配置热更新失败：服务发现初始化失败", zap.Error(err))
			return
		}
		if err := gw.Reload(c.Micro, next); err != nil {
			_ = next.Close()
			lg.Warn("网关配置热更新失败，保留旧配置", zap.Error(err))
			return
		}
	})
	stopWatch := config.Watch()
	app := &App{
		Cfg: cfg, Log: lg, Engine: engine, Gateway: gw, Started: time.Now(),
		bg: bg, stopBg: stopBg, Life: life, govCli: govClient,
		closers: []func(){cancelHot, stopWatch, gw.Close},
	}
	app.server = newServer(cfg, engine)

	lg.Info("网关已装配",
		zap.String("registry", reg.Name()),
		zap.Int("routes", len(gw.Routes())),
		zap.Strings("rules", gw.Routes()))
	return app, nil
}

func newServer(cfg *config.Config, engine *gin.Engine) *http.Server {
	return &http.Server{
		Addr:              fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port),
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       cfg.Server.ReadTimeout,
		WriteTimeout:      cfg.Server.WriteTimeout,
		IdleTimeout:       cfg.Server.IdleTimeout,
		MaxHeaderBytes:    1 << 20,
	}
}

var _ = middleware.NoCache

// closeDB 在装配中途失败时释放连接池。数据库现在先于模块解析打开，
// 白名单写错之类的早期错误必须顺手把连接关掉再退出。
func closeDB(db *gorm.DB) {
	if db == nil {
		return
	}
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}
