package logger

import (
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// TestRedactFieldsMasksSensitiveKeys 键名命中敏感词时必须整值替换，
// 不管值的原本类型是什么——手机号常用 int64 写入，只挡字符串会漏。
func TestRedactFieldsMasksSensitiveKeys(t *testing.T) {
	fields := []zapcore.Field{
		zap.String("user_password", "p@ss"),
		zap.String("api_key", "k-1"),
		zap.String("accessToken", "t-1"),
		zap.Int64("phone", 13800138000),
		zap.String("db.query.text", "SELECT * FROM sys_user WHERE phone = '13800138000'"),
	}
	out := redactFields(fields)
	m := map[string]zapcore.Field{}
	for _, f := range out {
		m[f.Key] = f
	}

	for _, k := range []string{"user_password", "api_key", "accessToken", "phone"} {
		if got := m[k].String; got != redacted {
			t.Fatalf("%s 应被掩码，实际 %q", k, got)
		}
	}
	if got := m["db.query.text"].String; strings.Contains(got, "13800138000") {
		t.Fatalf("SQL 里的字面量必须归一化，实际 %q", got)
	}
	if !strings.Contains(m["db.query.text"].String, "?") {
		t.Fatalf("应保留语句结构并替换字面量，实际 %q", m["db.query.text"].String)
	}
}

// TestRedactKeepsNonSensitiveKeys 脱敏不能误伤指标类字段：`token_count`
// 归一化后不以 token 结尾，`email_verified` 不以 email 结尾，都应原样保留。
func TestRedactKeepsNonSensitiveKeys(t *testing.T) {
	fields := []zapcore.Field{
		zap.String("token_count", "12"),
		zap.String("email_verified", "true"),
		zap.String("http.route", "/system/user"),
		zap.String("ratelimit_scope", "ip"),
	}
	for _, f := range redactFields(fields) {
		if f.String == redacted {
			t.Fatalf("%s 不该被掩码", f.Key)
		}
	}
}

// TestRedactDoesNotMutateInput 同一组 fields 会被多个 core 复用，
// 原地修改会串台到未启用脱敏的出口。
func TestRedactDoesNotMutateInput(t *testing.T) {
	fields := []zapcore.Field{zap.String("password", "p@ss")}
	_ = redactFields(fields)
	if fields[0].String != "p@ss" {
		t.Fatalf("不应修改调用方传入的 slice，实际 %q", fields[0].String)
	}
}

// TestNormalizeQueryCollapsesLiterals 字面量替换成 ?，语句骨架保留；
// 同一模板的不同取值应归一化成同一个字符串（否则聚合时全散开）。
func TestNormalizeQueryCollapsesLiterals(t *testing.T) {
	a := normalizeQuery("SELECT * FROM t WHERE name = 'a' AND id = 1", true)
	b := normalizeQuery("SELECT * FROM t WHERE name = 'b' AND id = 2", true)
	if a != b {
		t.Fatalf("字面量不同的同一模板应归一化一致:\n%s\n%s", a, b)
	}
	if !strings.Contains(a, "WHERE name = ?") {
		t.Fatalf("应只替换字面量，实际 %q", a)
	}
	// 转义的单引号不能把后半段语句吃掉
	esc := normalizeQuery(`INSERT INTO t (v) VALUES ('it''s ok')`, true)
	if !strings.Contains(esc, "VALUES (?)") {
		t.Fatalf("转义引号应整体视为一个字面量，实际 %q", esc)
	}
}

// TestNormalizeQueryDialectQuote 双引号的含义随方言而变：mysql/sqlite 下
// GORM 用它包值（必须替换），postgres 下它是标识符（必须保留）。
//
// 这一条是实测踩出来的：只按单引号处理时，"WHERE username = \"admin\"" 里的
// 用户名原样落盘，而数字规则又钻进引号内部，把时间值打成 "?.?"。
func TestNormalizeQueryDialectQuote(t *testing.T) {
	// mysql / sqlite：标识符用反引号，值用双引号
	my := normalizeQuery(
		"SELECT * FROM `sys_user` WHERE username = \"admin\" AND created_at = \"2026-12-13 22:15:51\" LIMIT 10",
		true)
	if strings.Contains(my, "admin") || strings.Contains(my, "22:15:51") {
		t.Fatalf("mysql 方言下双引号是值，不能残留: %q", my)
	}
	if !strings.Contains(my, "`sys_user`") {
		t.Fatalf("反引号标识符应保留: %q", my)
	}

	// postgres：标识符用双引号，值用单引号
	pg := normalizeQuery("SELECT * FROM \"sys_user\" WHERE username = 'admin' LIMIT 10", false)
	if !strings.Contains(pg, "\"sys_user\"") {
		t.Fatalf("postgres 方言下双引号是标识符，必须保留: %q", pg)
	}
	if strings.Contains(pg, "admin") {
		t.Fatalf("postgres 方言下单引号值仍要归一化: %q", pg)
	}
}

// TestNormalizeQueryTruncates 超长语句要截断，一条 SQL 撑爆日志配额
// 比丢字段更难排查。
func TestNormalizeQueryTruncates(t *testing.T) {
	long := "SELECT * FROM t WHERE x IN (" + strings.Repeat("'v',", 5000) + "'v')"
	got := normalizeQuery(long, true)
	if len([]rune(got)) > queryTextMaxLen {
		t.Fatalf("应截断到 %d 个字符，实际 %d", queryTextMaxLen, len([]rune(got)))
	}
}

// TestNewAppliesRedaction 端到端验一次装配：只测 redactFields 绿了，
// 但 New 里没包 redactCore 的话线上照样明文落盘。
func TestNewAppliesRedaction(t *testing.T) {
	dir := t.TempDir()
	cfg := configForTest(dir)
	cfg.Redact = true
	l, err := New(Options{Config: cfg, Service: "tenon"})
	if err != nil {
		t.Fatalf("创建日志器失败: %v", err)
	}
	l.Info("login", zap.String("password", "p@ss"), zap.String("user", "admin"))
	_ = l.Sync()

	data := readLogFile(t, dir)
	if strings.Contains(data, "p@ss") {
		t.Fatalf("口令不应落盘，实际 %s", data)
	}
	if !strings.Contains(data, redacted) {
		t.Fatalf("应有掩码标记，实际 %s", data)
	}
	if !strings.Contains(data, `"user":"admin"`) {
		t.Fatalf("非敏感字段应保留，实际 %s", data)
	}
}
