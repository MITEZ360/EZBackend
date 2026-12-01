package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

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

func TestValidate(t *testing.T) {
	if err := (&Config{Server: Server{Port: 0}}).Validate(); err == nil {
		t.Fatal("非法端口应报错")
	}
	bad := &Config{App: App{Env: "prod"}, Server: Server{Port: 9000}, JWT: JWT{Secret: DefaultJWTSecret, AccessTTL: time.Hour}}
	if err := bad.Validate(); err == nil {
		t.Fatal("生产环境使用默认密钥应报错")
	}
	good := &Config{App: App{Env: "prod"}, Server: Server{Port: 9000}, JWT: JWT{Secret: "a-very-long-and-random-production-secret-value"}}
	if err := good.Validate(); err != nil {
		t.Fatalf("合规配置不应报错: %v", err)
	}
	// 网关不签发令牌，允许使用默认密钥
	gw := &Config{App: App{Env: "prod"}, Server: Server{Port: 9000}, JWT: JWT{Secret: DefaultJWTSecret},
		Micro: Micro{Mode: "gateway"}}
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

// 环境清单是页头的跳转入口，写错等于多一个打不开的链接，启动时就该拦。
func TestLoadAppEnvironments(t *testing.T) {
	cfg, err := Load(writeConfig(t, `
app:
  env: dev
  environments:
    - env: dev
      name: 本地开发
      scheme: http
      host: 127.0.0.1
      port: 9020
      color: "#12b76a"
    - env: prod
      name: 生产环境
      scheme: https
      host: ops.example.com
      port: 443
      sort: 2
`))
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if len(cfg.App.Environments) != 2 {
		t.Fatalf("应解析出 2 条环境，实际 %d", len(cfg.App.Environments))
	}
	got := cfg.App.Environments[0]
	if got.Env != "dev" || got.Host != "127.0.0.1" || got.Port != 9020 || got.Color != "#12b76a" {
		t.Fatalf("解析结果不符: %+v", got)
	}
	if cfg.App.Environments[1].Sort != 2 {
		t.Fatalf("sort 未解析: %+v", cfg.App.Environments[1])
	}
}

func TestValidateAppEnvironmentsRejectsBadInput(t *testing.T) {
	cases := map[string][]AppEnvironment{
		"标识大写":   {{Env: "Prod", Host: "10.0.0.1"}},
		"标识数字开头": {{Env: "1prod", Host: "10.0.0.1"}},
		"标识重复":   {{Env: "dev", Host: "10.0.0.1"}, {Env: "dev", Host: "10.0.0.2"}},
		"协议非法":   {{Env: "dev", Scheme: "ftp", Host: "10.0.0.1"}},
		"端口越界":   {{Env: "dev", Port: 70000, Host: "10.0.0.1"}},
		"配色非法":   {{Env: "dev", Color: "red", Host: "10.0.0.1"}},
		"地址带协议":  {{Env: "dev", Host: "http://10.0.0.1"}},
		"地址带路径":  {{Env: "dev", Host: "10.0.0.1/api"}},
	}
	for name, list := range cases {
		if err := validateAppEnvironments(list); err == nil {
			t.Errorf("%s 应被拒绝: %+v", name, list)
		}
	}
	if err := validateAppEnvironments(nil); err != nil {
		t.Fatalf("空清单应通过: %v", err)
	}
}
