package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMain 隔离宿主环境注入的 PORT：默认用例断言端口配置本身，
// PORT 兜底由 TestPortEnvFallback 显式设置验证，避免在云平台上跑测试时漂移。
func TestMain(m *testing.M) {
	_ = os.Unsetenv("PORT")
	_ = os.Unsetenv("TENON_SERVER_PORT")
	os.Exit(m.Run())
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("写入配置失败: %v", err)
	}
	return p
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载默认配置失败: %v", err)
	}
	if cfg.Server.Port != 9000 {
		t.Fatalf("默认端口错误: %d", cfg.Server.Port)
	}
	if cfg.DB.ResolveDriver() != "sqlite" || cfg.Micro.Mode != "mono" {
		t.Fatalf("默认驱动/形态错误: %s %s", cfg.DB.ResolveDriver(), cfg.Micro.Mode)
	}
	if cfg.CacheKindHint() != "local" {
		t.Fatalf("默认应使用进程内缓存，实际: %s", cfg.CacheKindHint())
	}
	if cfg.Storage.Kind() != "local" {
		t.Fatalf("默认应使用本地存储，实际: %s", cfg.Storage.Kind())
	}
	if cfg.JWT.AccessTTL != 2*time.Hour {
		t.Fatalf("默认令牌有效期错误: %v", cfg.JWT.AccessTTL)
	}
	if cfg.JWT.Secret == "" {
		t.Fatal("未填充默认密钥")
	}
	if cfg.Security.DataEncryptKey != cfg.JWT.Secret {
		t.Fatal("未配置加密密钥时应复用 JWT 密钥")
	}
}

func TestLoadFileOverride(t *testing.T) {
	p := writeConfig(t, `
app:
  name: 测试应用
  env: test
server:
  port: 18081
db:
  driver: postgres
  dsn: "host=127.0.0.1"
micro:
  mode: gateway
  routes:
    - prefix: /api/v1
      service: core
`)
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.App.Name != "测试应用" || cfg.Server.Port != 18081 || cfg.DB.Driver != "postgres" {
		t.Fatalf("配置覆盖失败: %+v", cfg)
	}
	if cfg.Micro.Mode != "gateway" || len(cfg.Micro.Routes) != 1 || cfg.Micro.Routes[0].Service != "core" {
		t.Fatalf("微服务配置解析失败: %+v", cfg.Micro)
	}
}

func TestEnvOverride(t *testing.T) {
	t.Setenv("TENON_SERVER_PORT", "19000")
	t.Setenv("TENON_APP_ENV", "test")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Server.Port != 19000 {
		t.Fatalf("环境变量未生效: %d", cfg.Server.Port)
	}
	if cfg.App.Env != "test" {
		t.Fatalf("环境变量未生效: %s", cfg.App.Env)
	}
}

// unsetEnv 让测试内某个环境变量确定未设置，结束后恢复原值。
func unsetEnv(t *testing.T, key string) {
	t.Helper()
	old, had := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("取消环境变量 %s 失败: %v", key, err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

// TestPortEnvFallback 未设置 TENON_SERVER_PORT 时兼容 Cloud Run 等平台注入的 PORT；
// 显式 TENON_SERVER_PORT 优先；PORT 覆盖配置文件里的端口（平台分配口可能不同）。
func TestPortEnvFallback(t *testing.T) {
	unsetEnv(t, "TENON_SERVER_PORT")
	t.Setenv("PORT", "18080")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Server.Port != 18080 {
		t.Fatalf("PORT 应作为 server.port 兜底，实际 %d", cfg.Server.Port)
	}

	p := writeConfig(t, "server:\n  port: 18081\n")
	cfg, err = Load(p)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Server.Port != 18080 {
		t.Fatalf("PORT 应覆盖配置文件端口，实际 %d", cfg.Server.Port)
	}

	t.Setenv("TENON_SERVER_PORT", "19000")
	cfg, err = Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Server.Port != 19000 {
		t.Fatalf("显式 TENON_SERVER_PORT 应优先于 PORT，实际 %d", cfg.Server.Port)
	}
}

// TestLogDirEnvEmpty 容器形态用 TENON_LOG_DIR="" 关掉文件出口。
//
// 空字符串必须是「显式覆盖」，而不是被当成「未设置」退回默认 logs 目录：
// 容器里一旦落盘，日志就留在 Pod 内，节点采集器读不到，kubectl logs 也是空的。
func TestLogDirEnvEmpty(t *testing.T) {
	t.Setenv("TENON_LOG_DIR", "")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Log.Dir != "" {
		t.Fatalf("空环境变量应覆盖默认日志目录，实际 %q", cfg.Log.Dir)
	}
	if !cfg.Log.Console || !cfg.Log.Redact {
		t.Fatalf("容器形态仍应写 stdout 并开启脱敏，实际 console=%v redact=%v",
			cfg.Log.Console, cfg.Log.Redact)
	}
}

func TestValidate(t *testing.T) {
	if err := (&Config{Server: Server{Port: 0}}).Validate(); err == nil {
		t.Fatal("非法端口应报错")
	}
	bad := &Config{App: App{Env: "prod"}, Server: Server{Port: 9000}, JWT: JWT{Secret: DefaultJWTSecret, AccessTTL: time.Hour}}
	if err := bad.Validate(); err == nil {
		t.Fatal("生产环境使用默认密钥应报错")
	}
	good := &Config{App: App{Env: "prod"}, Server: Server{Port: 9000}, JWT: JWT{Secret: "a-very-long-and-random-production-secret-value"},
		Security: Security{InternalToken: "a-very-long-and-random-internal-token"}}
	if err := good.Validate(); err != nil {
		t.Fatalf("合规配置不应报错: %v", err)
	}
	// 网关不签发令牌，允许使用默认密钥
	gw := &Config{App: App{Env: "prod"}, Server: Server{Port: 9000}, JWT: JWT{Secret: DefaultJWTSecret},
		Security: Security{InternalToken: "a-very-long-and-random-internal-token"}, Micro: Micro{Mode: "gateway"}}
	if err := gw.Validate(); err != nil {
		t.Fatalf("网关形态不应校验令牌密钥: %v", err)
	}
	badDriver := &Config{Server: Server{Port: 9000}, DB: DB{Driver: "oracle"}, JWT: JWT{Secret: "x"}}
	if err := badDriver.Validate(); err == nil {
		t.Fatal("不支持的数据库驱动应报错")
	}
}

func TestGetAndOnChange(t *testing.T) {
	if _, err := Load(""); err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if Get() == nil || Get().Server.Port == 0 {
		t.Fatal("Get 应返回当前配置")
	}
	// 注册回调不应 panic；热更新由文件监听触发，见 docs/配置说明
	OnChange(func(*Config) {})
}

func TestMicroRoutesFromEnv(t *testing.T) {
	t.Setenv("TENON_MICRO_MODE", "gateway")
	t.Setenv("TENON_GATEWAY_ROUTES", "/api/v1=tenon-core, /uploads=tenon-file")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Micro.Mode != "gateway" {
		t.Fatalf("形态未生效: %s", cfg.Micro.Mode)
	}
	if len(cfg.Micro.Routes) != 2 {
		t.Fatalf("路由解析失败: %+v", cfg.Micro.Routes)
	}
	if cfg.Micro.Routes[1].Prefix != "/uploads" || cfg.Micro.Routes[1].Service != "tenon-file" {
		t.Fatalf("路由内容错误: %+v", cfg.Micro.Routes[1])
	}
}

func TestMicroModulesFromEnv(t *testing.T) {
	t.Setenv("TENON_MICRO_MODE", "service")
	t.Setenv("TENON_MICRO_MODULES", "user,role,dept")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if len(cfg.Micro.Modules) != 3 || cfg.Micro.Modules[0] != "user" {
		t.Fatalf("模块列表解析失败: %+v", cfg.Micro.Modules)
	}
}

func TestAutoDetectDependencies(t *testing.T) {
	p := writeConfig(t, `
db:
  driver: ""
  dsn: "tenon:pass@tcp(10.0.0.5:3306)/tenon?charset=utf8mb4"
redis:
  addr: "10.0.0.6:6379"
storage:
  type: auto
  s3:
    endpoint: "minio.internal:9000"
    bucket: "tenon"
mail:
  host: "smtp.internal"
  from: "tenon@internal"
`)
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if got := cfg.DB.ResolveDriver(); got != "mysql" {
		t.Fatalf("DSN 应推断为 mysql，实际: %s", got)
	}
	if !cfg.Redis.UseRedis() || cfg.Redis.EffectiveAddr() != "10.0.0.6:6379" {
		t.Fatalf("配置 addr 后应自动启用 Redis")
	}
	if cfg.Storage.Kind() != "s3" {
		t.Fatalf("配置 bucket 后应自动切换对象存储，实际: %s", cfg.Storage.Kind())
	}
	if !cfg.Mail.UseSMTP() {
		t.Fatal("配置 host 后应自动启用邮件")
	}
}

func TestExplicitDisable(t *testing.T) {
	p := writeConfig(t, `
redis:
  enabled: false
  addr: "10.0.0.6:6379"
mail:
  enabled: false
  host: "smtp.internal"
`)
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Redis.UseRedis() {
		t.Fatal("显式 enabled: false 应关闭 Redis")
	}
	if cfg.Mail.UseSMTP() {
		t.Fatal("显式 enabled: false 应关闭邮件")
	}
}

func TestResolveDriverFromDSN(t *testing.T) {
	cases := []struct{ driver, dsn, want string }{
		{"", "data/tenon.db", "sqlite"},
		{"", "postgres://u:p@db:5432/tenon", "postgres"},
		{"", "host=db user=u dbname=tenon port=5432", "postgres"},
		{"", "u:p@tcp(db:3306)/tenon", "mysql"},
		{"mysql", "anything", "mysql"},
	}
	for _, c := range cases {
		got := (DB{Driver: c.driver, DSN: c.dsn}).ResolveDriver()
		if got != c.want {
			t.Fatalf("driver=%q dsn=%q 期望 %s，实际 %s", c.driver, c.dsn, c.want, got)
		}
	}
}

// 环境清单已不再写在配置里：解析时多出来的 environments 段被忽略也不该报错，
// 老配置因此可以平滑升上来（地址与成员都在数据库里，启动只认 app.env）。
func TestLegacyAppEnvironmentsAreIgnored(t *testing.T) {
	cfg, err := Load(writeConfig(t, `
app:
  env: dev
  environments:
    - env: prod
      host: ops.example.com
      port: 443
`))
	if err != nil {
		t.Fatalf("老配置里的 environments 段不应导致加载失败: %v", err)
	}
	if cfg.App.Env != "dev" {
		t.Fatalf("app.env 应照常解析，实际 %q", cfg.App.Env)
	}
}

// 密钥类配置必须能用环境变量注入：容器部署不会把密钥写进镜像里的配置文件。
//
// 这条用例守的是一个真实踩过的坑——viper 的 Unmarshal 只合并「登记过默认值的
// 键」，jwt.secret 没有默认值时 TENON_JWT_SECRET 在 Get 上能读到、却进不了
// 结构体，prod 于是拿着默认串拒绝启动，而文档一直写着"可以用环境变量注入"。
func TestSecretsFromEnv(t *testing.T) {
	const secret = "0123456789abcdef0123456789abcdef"
	t.Setenv("TENON_JWT_SECRET", secret)
	t.Setenv("TENON_SECURITY_INTERNAL_TOKEN", "internal-token-from-env")
	t.Setenv("TENON_SECURITY_DATA_ENCRYPT_KEY", "data-encrypt-key-from-env-0123456789ab")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.JWT.Secret != secret {
		t.Fatalf("TENON_JWT_SECRET 未生效: %q", cfg.JWT.Secret)
	}
	if cfg.Security.InternalToken != "internal-token-from-env" {
		t.Fatalf("TENON_SECURITY_INTERNAL_TOKEN 未生效: %q", cfg.Security.InternalToken)
	}
	if cfg.Security.DataEncryptKey != "data-encrypt-key-from-env-0123456789ab" {
		t.Fatalf("TENON_SECURITY_DATA_ENCRYPT_KEY 未生效: %q", cfg.Security.DataEncryptKey)
	}
}

// TestConsistencyFingerprint 指纹只用来比对「多实例的敏感配置是否一致」，
// 所以要求稳定、短、且对任何一项变化敏感。
func TestConsistencyFingerprint(t *testing.T) {
	mk := func(secret, token, key string) *Config {
		c := &Config{}
		c.JWT.Secret = secret
		c.Security.InternalToken = token
		c.Security.DataEncryptKey = key
		return c
	}
	base := mk("s3cr3t", "tok", "key")
	got := base.ConsistencyFingerprint()
	if len(got) != 8 {
		t.Fatalf("指纹应为 8 位，实际 %q", got)
	}
	if mk("s3cr3t", "tok", "key").ConsistencyFingerprint() != got {
		t.Fatal("相同配置应得到相同指纹")
	}
	for _, other := range []*Config{
		mk("s3cr3t2", "tok", "key"),
		mk("s3cr3t", "tok2", "key"),
		mk("s3cr3t", "tok", "key2"),
	} {
		if other.ConsistencyFingerprint() == got {
			t.Fatal("任何一项密钥变化都应改变指纹")
		}
	}
	// 分隔符必须存在：否则 ("ab","c") 与 ("a","bc") 会算出同一个值
	if mk("ab", "c", "").ConsistencyFingerprint() == mk("a", "bc", "").ConsistencyFingerprint() {
		t.Fatal("字段拼接不能有歧义")
	}
	var nilCfg *Config
	if nilCfg.ConsistencyFingerprint() != "" {
		t.Fatal("nil 配置应返回空指纹")
	}
}

// TestOnChangeCancel 注销回调后数量回到原值，重复注销不报错。
func TestOnChangeCancel(t *testing.T) {
	holder.mu.Lock()
	before := len(holder.onApply)
	holder.mu.Unlock()

	cancel := OnChange(func(*Config) {})
	holder.mu.Lock()
	mid := len(holder.onApply)
	holder.mu.Unlock()
	if mid != before+1 {
		t.Fatalf("注册后回调数应为 %d，实际 %d", before+1, mid)
	}
	cancel()
	cancel()
	holder.mu.Lock()
	after := len(holder.onApply)
	holder.mu.Unlock()
	if after != before {
		t.Fatalf("注销后回调数应回到 %d，实际 %d", before, after)
	}
}

// TestEmailRegisterValidation 邮箱注册开启时必须配齐邮件服务与允许名单，
// 避免"开放注册但谁都能注册"或验证码发不出去。
func TestEmailRegisterValidation(t *testing.T) {
	base := func() *Config {
		c := &Config{App: App{Env: "dev"}, Server: Server{Port: 9000}}
		c.CN.RegisterEnabled = true
		c.CN.EmailRegisterEnabled = true
		return c
	}
	c := base()
	c.Mail.Provider = "mock"
	if err := c.Validate(); err == nil {
		t.Fatal("缺少允许名单时校验应失败")
	}
	c.CN.EmailDomains = []string{"example.com"}
	if err := c.Validate(); err != nil {
		t.Fatalf("mock + 域名配置应通过: %v", err)
	}
	c.Mail.Provider = "smtp"
	if err := c.Validate(); err == nil {
		t.Fatal("smtp 缺少 host 时校验应失败")
	}
	c.Mail.Host = "smtp.example.com"
	if err := c.Validate(); err != nil {
		t.Fatalf("smtp + host 应通过: %v", err)
	}
	c.Mail.Provider = "invalid"
	if err := c.Validate(); err == nil {
		t.Fatal("未知 mail.provider 应被拒绝")
	}
}
