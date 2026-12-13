package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/config"
)

// TestRandomPasswordMeetsPolicy 一次性初始口令必须能通过最严格的口令策略。
//
// 这条不是形式检查：prod 下没配 TENON_ADMIN_PASSWORD 时，生成的口令若过不了
// 自己的强度校验，用户首次登录改密会被自己的策略拦住，而初始口令已经写进
// 0600 文件、日志也提示过了——故障现场非常难解释。
func TestRandomPasswordMeetsPolicy(t *testing.T) {
	strict := authn.PasswordPolicy{MinLen: 12, Level: 3}
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		pwd, err := randomPassword(24)
		if err != nil {
			t.Fatalf("生成口令失败: %v", err)
		}
		if len([]rune(pwd)) != 24 {
			t.Fatalf("口令长度应为 24，实际 %d：%q", len([]rune(pwd)), pwd)
		}
		if err := authn.ValidatePassword(pwd, strict); err != nil {
			t.Fatalf("生成的口令不满足强度策略: %v（%q）", err, pwd)
		}
		if seen[pwd] {
			t.Fatalf("连续生成出现重复口令：%q", pwd)
		}
		seen[pwd] = true
	}
}

// TestDevUsesDefaultPassword dev/test 保留固定口令，保证「30 秒跑起来」与
// README、演示脚本、集成测试的既有约定不被破坏。
func TestDevUsesDefaultPassword(t *testing.T) {
	pwd, err := initialAdminPassword(nil, &config.Config{App: config.App{Env: "dev"}})
	if err != nil {
		t.Fatalf("dev 环境不应报错: %v", err)
	}
	if pwd != defaultAdminPassword {
		t.Fatalf("dev 环境应返回内置口令，实际 %q", pwd)
	}
}

// TestProdRejectsDefaultPassword 是这条机制的核心断言：prod 不允许使用仓库里
// 能查到的口令，无论 seed 是否开启。
func TestProdRejectsDefaultPassword(t *testing.T) {
	t.Setenv("TENON_ADMIN_PASSWORD", "")
	t.Setenv("TENON_ADMIN_PASSWORD_FILE", filepath.Join(t.TempDir(), "pwd.txt"))

	cfg := &config.Config{App: config.App{Env: "prod"}}
	pwd, err := initialAdminPassword(nil, cfg)
	if err != nil {
		t.Fatalf("prod 未配环境变量时应生成随机口令，实际报错: %v", err)
	}
	if pwd == defaultAdminPassword {
		t.Fatal("prod 环境不得使用内置默认口令")
	}
	file := os.Getenv("TENON_ADMIN_PASSWORD_FILE")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("未写出一性口令文件: %v", err)
	}
	if strings.TrimSpace(string(data)) != pwd {
		t.Fatal("口令文件内容与返回口令不一致")
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("读取文件权限失败: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("口令文件权限应为 0600，实际 %o", info.Mode().Perm())
	}
}

// TestProdHonorsExplicitPassword 部署方显式提供口令时直接采用，且弱口令被拒。
func TestProdHonorsExplicitPassword(t *testing.T) {
	cfg := &config.Config{
		App:      config.App{Env: "prod"},
		Security: config.Security{PasswordMinLen: 12, PasswordStrength: 3},
	}

	t.Setenv("TENON_ADMIN_PASSWORD", "Str0ng!Passw0rd#2026")
	got, err := initialAdminPassword(nil, cfg)
	if err != nil {
		t.Fatalf("满足策略的口令不应被拒: %v", err)
	}
	if got != "Str0ng!Passw0rd#2026" {
		t.Fatalf("应采用显式口令，实际 %q", got)
	}

	t.Setenv("TENON_ADMIN_PASSWORD", "weakpass")
	if _, err := initialAdminPassword(nil, cfg); err == nil {
		t.Fatal("弱口令应被拒绝")
	}
}

// TestDemoAccountOnlyOutsideProd 演示账号只应出现在非 prod 环境。
func TestDemoAccountOnlyOutsideProd(t *testing.T) {
	if !shouldSeedDemo(&config.Config{App: config.App{Env: "dev"}}) {
		t.Fatal("dev 应创建演示账号")
	}
	if shouldSeedDemo(&config.Config{App: config.App{Env: "prod"}}) {
		t.Fatal("prod 不得创建演示账号")
	}
}
