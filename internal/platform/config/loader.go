// Package config 基于 Viper 提供分层配置：默认值 -> 配置文件 -> 环境变量 -> 动态覆盖。
// 环境变量约定：TENON_SERVER_PORT 对应 server.port（点号替换为下划线）；
// 未设置 TENON_SERVER_PORT 时兼容云原生标准 PORT 环境变量。
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"
)

// Holder 保存配置实例，支持并发读取与热更新回调。
//
// 配置快照不可变：Load/Apply/reload 每次构造全新的 *Config，再通过原子指针
// 整体替换；读取方调用 Get() 拿到的快照在本轮请求内保持一致，不会出现
// 原地覆盖结构体或字符串/slice 头撕裂的数据竞争。
type onChangeEntry struct {
	id uint64
	fn func(*Config)
}

type Holder struct {
	mu        sync.RWMutex
	cfg       atomic.Pointer[Config]
	path      string
	overrides map[string]any
	onApply   []onChangeEntry
	nextID    uint64
}

var holder = &Holder{}

// Load 加载配置；文件不存在时使用内置默认值，保证开箱即用。
func Load(path string) (*Config, error) {
	_, cfg, err := build(path, nil)
	if err != nil {
		return nil, err
	}
	holder.mu.Lock()
	holder.cfg.Store(cfg)
	holder.path, holder.overrides = path, nil
	holder.mu.Unlock()
	return cfg, nil
}

// Apply 用运行时覆盖值重建配置并立即生效。
//
// overrides 的键是 mapstructure 点分路径（如 security.captcha_enabled），
// 值可以是 string / bool / int / float64 / []string。覆盖值优先级高于
// 配置文件与默认值，低于显式环境变量绑定之外的部分——管理端可编辑项
// 不应同时用环境变量固定，否则以环境变量为准的部署约定会被打破。
func Apply(overrides map[string]any) (*Config, error) {
	holder.mu.RLock()
	path := holder.path
	holder.mu.RUnlock()
	_, cfg, err := build(path, overrides)
	if err != nil {
		return nil, err
	}
	holder.mu.Lock()
	holder.cfg.Store(cfg)
	holder.overrides = overrides
	cbs := make([]func(*Config), 0, len(holder.onApply))
	for _, e := range holder.onApply {
		cbs = append(cbs, e.fn)
	}
	holder.mu.Unlock()
	for _, cb := range cbs {
		cb(cfg)
	}
	return cfg, nil
}

// build 构建一份独立配置：默认值 -> 配置文件 -> 环境变量 -> 运行时覆盖。
func build(path string, overrides map[string]any) (*viper.Viper, *Config, error) {
	v := viper.New()
	setDefaults(v)
	if path != "" {
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			var nf viper.ConfigFileNotFoundError
			if !errors.As(err, &nf) {
				return nil, nil, fmt.Errorf("读取配置文件失败: %w", err)
			}
		}
	}
	v.SetEnvPrefix("TENON")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	// 环境变量优先级高于配置文件，但 viper 的 Unmarshal 并不完全照这个规则走：
	// 只登记过默认值的键才合并 env，切片还会丢掉逗号分隔。所以这里对每个键
	// 显式判一次环境变量并 v.Set（Set 的优先级最高，Unmarshal 一定拿到），
	// 切片交给 BindEnv 由 viper 按逗号切分。
	//
	// env 名必须显式给出：单参 BindEnv 不套 EnvKeyReplacer，jwt.secret 会被
	// 拼成 TENON_JWT.SECRET。
	envName := func(key string) string {
		return "TENON_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
	}
	sliceKeys := map[string]bool{
		"micro.modules": true, "micro.registry.endpoints": true,
		"storage.allow_ext": true, "cors.allow_origins": true,
		"server.trusted_proxies": true, "gov.snapshot_parts": true,
		"cn.email_domains": true, "cn.email_allowlist": true,
	}
	// 后半段是没有默认值、配置里也可能缺省的键（敏感项与容器注入项），
	// AllKeys 看不到，所以并进来一起处理。
	for _, key := range append(v.AllKeys(), []string{
		"micro.modules", "micro.registry.endpoints", "storage.allow_ext", "cors.allow_origins",
		"server.trusted_proxies", "gov.snapshot_parts",
		"db.driver", "db.dsn",
		"redis.addr", "redis.password", "redis.username",
		"storage.type", "storage.local_dir", "storage.base_url",
		"storage.s3.endpoint", "storage.s3.region", "storage.s3.bucket",
		"storage.s3.access_key", "storage.s3.secret_key", "storage.s3.public_url", "storage.s3.use_ssl",
		"storage.r2.account_id", "storage.r2.bucket", "storage.r2.access_key", "storage.r2.secret_key",
		"storage.r2.public_url", "storage.r2.endpoint",
		"cache.type", "cache.kv.account_id", "cache.kv.namespace_id", "cache.kv.api_token",
		"cache.kv.api_base", "cache.kv.prefix", "cache.kv.timeout", "cache.kv.optional",
		"mail.provider", "mail.host", "mail.username", "mail.password", "mail.from",
		"runtime.stateless", "runtime.instance_id", "runtime.instances",
		"db.auto_migrate", "db.seed", "security.captcha_enabled", "rate_limit.enabled",
		"migration.mode", "migration.table_name",
		"backup.enabled", "backup.dir", "backup.retain", "backup.compress", "backup.allow_restore",
		"oauth.enabled", "oauth.callback_base", "oauth.frontend_path", "oauth.state_ttl",
		"docs.enabled", "docs.path",
		"cluster.enabled", "cluster.name", "cluster.advertise_addr",
		"cn.register_enabled", "cn.email_register_enabled", "cn.email_domains", "cn.email_allowlist",
		"cn.sms_login_enabled", "cn.code_ttl", "cn.code_length", "cn.daily_send_limit",
		"sms.enabled", "sms.provider", "sms.access_key_id", "sms.access_key_secret", "sms.sign_name",
		"sms.template_code", "sms.region", "sms.endpoint",
		"payment.enabled",
		"payment.wechat.enabled", "payment.wechat.app_id", "payment.wechat.mch_id", "payment.wechat.api_key",
		"payment.wechat.notify_url", "payment.wechat.sign_type", "payment.wechat.sandbox",
		"payment.alipay.enabled", "payment.alipay.app_id", "payment.alipay.private_key",
		"payment.alipay.public_key", "payment.alipay.notify_url", "payment.alipay.return_url", "payment.alipay.sandbox",
		"jwt.secret", "security.internal_token", "security.data_encrypt_key",
		"server.tls_cert", "server.tls_key", "micro.registry.dns_suffix", "gov.control_url",
	}...) {
		env := envName(key)
		if _, ok := os.LookupEnv(env); !ok {
			continue
		}
		if sliceKeys[key] {
			_ = v.BindEnv(key, env)
			continue
		}
		v.Set(key, os.Getenv(env))
	}
	// 云原生平台（Cloud Run 等）标准注入 PORT；未显式设置 TENON_SERVER_PORT 时
	// 用它作为 server.port 的兜底，优先级高于配置文件（容器内配置的端口通常
	// 与平台分配的 PORT 不同，否则探活失败）。显式 TENON_SERVER_PORT 始终优先。
	if _, ok := os.LookupEnv("TENON_SERVER_PORT"); !ok {
		if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
			v.Set("server.port", port)
		}
	}
	cfg := &Config{}
	for k, val := range overrides {
		// viper 的 Set 支持点分路径，且优先级高于配置文件与环境变量。
		// 管理端覆盖项只包含非部署类参数，部署类（DB/Redis/端口/密钥）
		// 不在可编辑清单内，因此不会与容器环境变量约定冲突。
		v.Set(k, val)
	}
	if err := v.Unmarshal(cfg); err != nil {
		return nil, nil, fmt.Errorf("解析配置失败: %w", err)
	}
	applyEnvFallbacks(cfg)
	applyMicroRoutesEnv(cfg)
	applyOAuthEnvOverrides(cfg)
	if err := cfg.Validate(); err != nil {
		return nil, nil, err
	}
	return v, cfg, nil
}

// Get 返回当前配置快照。返回值在下次 Load/Apply/reload 之前保持不可变，
// 调用方不得修改其字段；热更新相关字段应在请求入口读取一次快照复用。
func Get() *Config { return holder.cfg.Load() }

// OnChange 注册配置热更新回调，返回注销函数。
//
// 注销用于装配失败回滚与测试重复装配：回调持有运行中的组件指针，
// 不注销会让旧实例被配置变更事件反复调用。
func OnChange(fn func(*Config)) (cancel func()) {
	holder.mu.Lock()
	holder.nextID++
	id := holder.nextID
	holder.onApply = append(holder.onApply, onChangeEntry{id: id, fn: fn})
	holder.mu.Unlock()
	return func() {
		holder.mu.Lock()
		defer holder.mu.Unlock()
		for i := range holder.onApply {
			if holder.onApply[i].id == id {
				holder.onApply = append(holder.onApply[:i], holder.onApply[i+1:]...)
				return
			}
		}
	}
}

// Watch 监听配置文件变更并热更新，返回停止监听的函数（可重复调用）。
//
// 不沿用 viper.WatchConfig：它不返回句柄，监听 goroutine 无法停止。同一进程里
// 多次装配（测试、重启的守护进程）时，残留的监听器会在后台扫目录——fsnotify
// 的 Lstat 会读 time.Local，与下一次装配写 time.Local 直接构成数据竞争；而且
// 停机时也没法交代「监听停在哪一刻」。
//
// 监听的是目录而不是文件本身：K8s ConfigMap 更新是写入新文件后 rename 覆盖，
// 盯着文件会守着旧 inode 再也收不到事件；目录事件按文件名过滤，只认目标文件。
func Watch() (stop func()) {
	holder.mu.RLock()
	path := holder.path
	holder.mu.RUnlock()
	if path == "" {
		return func() {}
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return func() {}
	}
	if err := w.Add(filepath.Dir(path)); err != nil {
		_ = w.Close()
		return func() {}
	}
	base := filepath.Base(path)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer w.Close()
		for {
			select {
			case <-done:
				return
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if filepath.Base(ev.Name) != base {
					continue
				}
				if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
					continue
				}
				reloadFromFile(path)
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
				// 监听出错不退出循环：保留旧配置，等下一次写入事件重试。
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			// 等事件循环真正退出再返回：调用方（停机、测试清理）之后才会
			// 进入下一步，不能留一个仍在运行的监听 goroutine。
			wg.Wait()
		})
	}
}

// reloadFromFile 重新解析配置文件并原地覆盖当前配置，触发 OnChange 回调。
//
// 文件变化后仍叠加运行时覆盖：管理端配置的优先级高于本地文件，
// 否则改一次文件就会把管理端设置悄悄打回。解析失败（写了一半、校验不过）
// 保留旧配置不动，等下一次写入事件。
func reloadFromFile(path string) {
	holder.mu.RLock()
	overrides := holder.overrides
	holder.mu.RUnlock()
	_, cfg, err := build(path, overrides)
	if err != nil {
		return
	}
	holder.mu.Lock()
	holder.cfg.Store(cfg)
	cbs := make([]func(*Config), 0, len(holder.onApply))
	for _, e := range holder.onApply {
		cbs = append(cbs, e.fn)
	}
	holder.mu.Unlock()
	for _, cb := range cbs {
		cb(cfg)
	}
}

// applyMicroRoutesEnv 支持用环境变量提供网关转发规则，
// 形如 TENON_GATEWAY_ROUTES="/api/v1=tenon-core,/uploads=tenon-file"。
// 配置文件中已显式声明 routes 时以文件为准。
func applyMicroRoutesEnv(c *Config) {
	if len(c.Micro.Routes) > 0 {
		return
	}
	raw := strings.TrimSpace(os.Getenv("TENON_GATEWAY_ROUTES"))
	if raw == "" {
		return
	}
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		prefix, service, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		c.Micro.Routes = append(c.Micro.Routes, ProxyRoute{
			Prefix: strings.TrimSpace(prefix), Service: strings.TrimSpace(service),
		})
	}
}

// DefaultJWTSecret 是内置的开发用密钥，生产环境必须显式覆盖。
