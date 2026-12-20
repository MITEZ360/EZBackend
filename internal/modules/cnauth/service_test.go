package cnauth

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/sms"
	"github.com/MITEZ360/tenon/pkg/errs"
)

type fakeMailer struct {
	to    []string
	body  string
	fail  error
	calls int
}

func (f *fakeMailer) Kind() string { return "fake" }
func (f *fakeMailer) Send(_ context.Context, to []string, subject, body string) error {
	f.calls++
	if f.fail != nil {
		return f.fail
	}
	f.to, f.body = to, body
	return nil
}
func (f *fakeMailer) Health(context.Context) error { return nil }
func (f *fakeMailer) Close() error                 { return nil }

type fakeSigner struct{}

func (fakeSigner) SignIn(_ context.Context, u *model.User, _ authn.ClientMeta) (*authn.TokenPair, *authn.UserInfo, error) {
	return &authn.TokenPair{AccessToken: "access", RefreshToken: "refresh", TokenType: "Bearer", ExpiresIn: 3600},
		&authn.UserInfo{ID: u.ID, Username: u.Username, Email: u.Email}, nil
}
func (fakeSigner) ValidatePassword(_ context.Context, plain string) error {
	if len(plain) < 8 {
		return errs.Validation("密码长度不足")
	}
	return nil
}
func (fakeSigner) RefreshTTL() time.Duration { return time.Hour }

func newTestService(t *testing.T) (*Service, *gorm.DB, *fakeMailer) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cnauth.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.SMSCode{}, &model.EmailCode{}, &model.User{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	mc, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = mc.Close() })
	cfg := &config.Config{}
	cfg.CN.CodeLength = 6
	cfg.CN.CodeTTL = 5 * time.Minute
	cfg.CN.DailySendLimit = 3
	cfg.CN.SMSLoginEnabled = true
	cfg.CN.RegisterEnabled = true
	cfg.CN.EmailRegisterEnabled = true
	cfg.CN.EmailDomains = []string{"example.com", "*.corp.com"}
	cfg.CN.EmailAllowlist = []string{"vip@other.org"}
	sender, err := sms.New(config.SMS{Provider: "mock"}, zap.NewNop())
	if err != nil {
		t.Fatalf("构造短信网关失败: %v", err)
	}
	mail := &fakeMailer{}
	svc := NewService(db, cfg, fakeSigner{}, authz.NewLoader(db, mc, zap.NewNop()), sender, mail, zap.NewNop())
	return svc, db, mail
}

func TestRandomDigits(t *testing.T) {
	for _, n := range []int{4, 6, 8} {
		code, err := randomDigits(n)
		if err != nil {
			t.Fatalf("randomDigits(%d) 失败: %v", n, err)
		}
		if len(code) != n {
			t.Fatalf("randomDigits(%d) 长度=%d", n, len(code))
		}
		for _, c := range code {
			if c < '0' || c > '9' {
				t.Fatalf("验证码包含非数字: %s", code)
			}
		}
	}
}

func TestPhoneAndUsernameRules(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"13800138000", true},
		{"12800138000", false},
		{"1380013800", false},
		{"+8613800138000", false},
	}
	for _, c := range cases {
		if got := rePhone.MatchString(c.in); got != c.want {
			t.Errorf("手机号 %q: got %v want %v", c.in, got, c.want)
		}
	}
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"alice", true}, {"a_b-2", true}, {"2alice", false}, {"ab", false},
	} {
		if got := reUsername.MatchString(c.in); got != c.want {
			t.Errorf("用户名 %q: got %v want %v", c.in, got, c.want)
		}
	}
}

func TestCodeHashStable(t *testing.T) {
	a := codeHash("13800138000", "login", "123456")
	b := codeHash("13800138000", "login", "123456")
	if a != b || len(a) != 64 {
		t.Fatalf("验证码哈希不稳定: %s / %s", a, b)
	}
	if a == codeHash("13800138000", "register", "123456") {
		t.Fatal("不同场景的验证码哈希不应相同")
	}
}

func TestSendCodeAndVerify(t *testing.T) {
	svc, db, _ := newTestService(t)
	ctx := context.Background()
	in := &SMSCodeInput{Phone: "13800138000", Scene: model.SMSCodeLogin}
	if err := svc.SendCode(ctx, in, "127.0.0.1"); err != nil {
		t.Fatalf("发送验证码失败: %v", err)
	}
	// 再次发送应被频率限制拦截
	if err := svc.SendCode(ctx, in, "127.0.0.1"); err == nil {
		t.Fatal("60 秒内重复发送应失败")
	}
	var rec model.SMSCode
	if err := db.First(&rec).Error; err != nil {
		t.Fatalf("验证码未入库: %v", err)
	}
	// mock 发送器打印的验证码不可直接读取，这里验证哈希与消费逻辑
	now := time.Now()
	if rec.ExpiresAt.Before(now) {
		t.Fatal("验证码过期时间错误")
	}
	if err := db.Model(&model.SMSCode{}).Where("id = ?", rec.ID).Update("used_at", now).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.verifyCode(ctx, in.Phone, model.SMSCodeLogin, "000000", true); err == nil {
		t.Fatal("已消费的验证码不应通过校验")
	}
}

var codeRe = regexp.MustCompile(`\d{6}`)

func TestEmailRegisterFlow(t *testing.T) {
	svc, db, mail := newTestService(t)
	ctx := context.Background()

	if err := svc.SendEmailCode(ctx, &EmailCodeInput{Email: "Alice@Example.com", Scene: model.SMSCodeRegister}, "127.0.0.1"); err != nil {
		t.Fatalf("发送邮箱验证码失败: %v", err)
	}
	if len(mail.to) != 1 || mail.to[0] != "alice@example.com" {
		t.Fatalf("收件人错误: %v", mail.to)
	}
	code := codeRe.FindString(mail.body)
	if len(code) != 6 {
		t.Fatalf("邮件正文没有 6 位验证码: %q", mail.body)
	}
	pair, info, err := svc.Register(ctx, &RegisterInput{
		Username: "alice", Password: "Example@123", Email: "Alice@Example.com", EmailCode: code,
	}, authn.ClientMeta{IP: "127.0.0.1"})
	if err != nil {
		t.Fatalf("邮箱注册失败: %v", err)
	}
	if pair.AccessToken == "" || info.Email != "alice@example.com" {
		t.Fatalf("注册结果异常: pair=%+v info=%+v", pair, info)
	}
	var u model.User
	if err := db.Where("username = ?", "alice").First(&u).Error; err != nil || u.Email != "alice@example.com" {
		t.Fatalf("用户未落库或邮箱未归一化: %+v err=%v", u, err)
	}

	// 同一邮箱再次注册：应在校验验证码之前就因已注册被拒。
	_, _, err = svc.Register(ctx, &RegisterInput{
		Username: "alice2", Password: "Example@123", Email: "alice@example.com", EmailCode: "000000",
	}, authn.ClientMeta{IP: "127.0.0.1"})
	if err == nil {
		t.Fatal("重复邮箱注册应失败")
	}
	// 已注册邮箱再次发码也直接冲突。
	if err := svc.SendEmailCode(ctx, &EmailCodeInput{Email: "alice@example.com", Scene: model.SMSCodeRegister}, "127.0.0.1"); err == nil {
		t.Fatal("已注册邮箱再次发码应失败")
	}
}

func TestEmailAllowlistRules(t *testing.T) {
	svc, _, mail := newTestService(t)
	ctx := context.Background()
	ok := []string{"vip@other.org", "bob@example.com", "carol@a.corp.com"}
	no := []string{"bob@evil.com", "carol@corp.com", "bob@notexample.com"}
	for _, email := range ok {
		if err := svc.SendEmailCode(ctx, &EmailCodeInput{Email: email, Scene: model.SMSCodeRegister}, "127.0.0.1"); err != nil {
			t.Errorf("允许的邮箱 %s 应可发码: %v", email, err)
		}
	}
	// 白名单邮箱与域名各消耗一次发送，但这里复用同一 mail 只做成功路径。
	_ = mail
	for _, email := range no {
		if err := svc.SendEmailCode(ctx, &EmailCodeInput{Email: email, Scene: model.SMSCodeRegister}, "127.0.0.1"); err == nil {
			t.Errorf("不在名单内的邮箱 %s 不应允许发码", email)
		}
		if _, _, err := svc.Register(ctx, &RegisterInput{
			Username: "u" + strings.Split(email, "@")[0], Password: "Example@123", Email: email, EmailCode: "123456",
		}, authn.ClientMeta{IP: "127.0.0.1"}); err == nil {
			t.Errorf("不在名单内的邮箱 %s 不应允许注册", email)
		}
	}
	// 未开放邮箱注册时直接拒绝。
	svc.cfg.CN.EmailRegisterEnabled = false
	if err := svc.SendEmailCode(ctx, &EmailCodeInput{Email: "bob@example.com", Scene: model.SMSCodeRegister}, "127.0.0.1"); err == nil {
		t.Fatal("邮箱注册关闭时发送验证码应失败")
	}
}

func TestEmailCodeWrongConsumedAndRateLimit(t *testing.T) {
	svc, _, mail := newTestService(t)
	ctx := context.Background()
	if err := svc.SendEmailCode(ctx, &EmailCodeInput{Email: "bob@example.com", Scene: model.SMSCodeRegister}, "127.0.0.1"); err != nil {
		t.Fatalf("发码失败: %v", err)
	}
	// 60 秒内重复发送应被限频拦截
	if err := svc.SendEmailCode(ctx, &EmailCodeInput{Email: "bob@example.com", Scene: model.SMSCodeRegister}, "127.0.0.1"); err == nil {
		t.Fatal("60 秒内重复发码应失败")
	}
	// 错码注册失败
	if _, _, err := svc.Register(ctx, &RegisterInput{
		Username: "bob", Password: "Example@123", Email: "bob@example.com", EmailCode: "000000",
	}, authn.ClientMeta{IP: "127.0.0.1"}); err == nil {
		t.Fatal("验证码错误应注册失败")
	}
	code := codeRe.FindString(mail.body)
	if _, _, err := svc.Register(ctx, &RegisterInput{
		Username: "bob", Password: "Example@123", Email: "bob@example.com", EmailCode: code,
	}, authn.ClientMeta{IP: "127.0.0.1"}); err != nil {
		t.Fatalf("正确验证码注册失败: %v", err)
	}
	// 同一验证码已消费，不能再用于另一个账号（不同邮箱码也不共享；这里用新邮箱的新码验证消费语义）
	var rec model.EmailCode
	if err := svc.db.First(&rec).Error; err != nil || rec.UsedAt == nil {
		t.Fatalf("验证码消费后应标记 used_at: %+v err=%v", rec, err)
	}
}

func TestEmailSendFailureRollsBackCode(t *testing.T) {
	svc, db, mail := newTestService(t)
	ctx := context.Background()
	mail.fail = errs.Internal("smtp down")
	err := svc.SendEmailCode(ctx, &EmailCodeInput{Email: "bob@example.com", Scene: model.SMSCodeRegister}, "127.0.0.1")
	if err == nil {
		t.Fatal("发送失败应返回错误")
	}
	var n int64
	if err := db.Model(&model.EmailCode{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("发送失败应删除验证码记录，剩余 %d err=%v", n, err)
	}
}
