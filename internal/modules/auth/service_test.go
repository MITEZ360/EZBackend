package auth

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/pquerna/otp/totp"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/crypto"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// ---------------------------------------------------------------- 测试装置

// stubMenuProvider 顶替菜单模块：个人资料里只透传它给的菜单与权限点。
type stubMenuProvider struct {
	menus []*model.Menu
	perms []string
	err   error
	calls int
}

func (s *stubMenuProvider) ForUser(context.Context, string, bool) ([]*model.Menu, []string, error) {
	s.calls++
	return s.menus, s.perms, s.err
}

type harness struct {
	*Service
	menus *stubMenuProvider
}

const testPassword = "Passw0rd"

func newHarness(t *testing.T, tune ...func(*config.Config)) *harness {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "auth.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.UserRole{}, &model.RoleMenu{},
		&model.Menu{}, &model.Dept{}, &model.Session{}, &model.UserRecoveryCode{},
		&model.UserOAuthBinding{}, &model.LoginLog{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}

	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	cfg := &config.Config{}
	cfg.App.Name = "Tenon"
	cfg.Security = config.Security{
		PasswordMinLen:   8,
		PasswordStrength: 2,
		MaxLoginFail:     3,
		// 默认把验证码阶梯关掉（阈值调高），让既有用例只验证凭据与锁定逻辑；
		// 阶梯本身由 TestLoginFailLadder 显式配置验证。
		FailCaptchaAfter: 100,
		LockDuration:     time.Minute,
		DataEncryptKey:   "unit-test-data-encrypt-key-0001",
	}
	for _, f := range tune {
		f(cfg)
	}

	jwtMgr := authn.NewManager(config.JWT{
		Secret: "unit-test-jwt-secret-key-32bytes!!", Issuer: "tenon-test",
		AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour,
	})
	menus := &stubMenuProvider{}
	svc := NewService(db, c, jwtMgr, authn.NewCaptcha(c), cfg, zap.NewNop(),
		authz.NewLoader(db, c, zap.NewNop()), menus)
	return &harness{Service: svc, menus: menus}
}

func mustCreate(t *testing.T, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatalf("写测试数据失败: %v", err)
	}
}

// bcrypt 故意慢，每条用例各算一次会把这组测试拖到十几秒；
// 同一个明文的口令哈希可复用，测试之间没有独立性要求。
var (
	hashOnce sync.Once
	hashVal  string
)

func testPasswordHash(t *testing.T) string {
	t.Helper()
	hashOnce.Do(func() {
		v, err := authn.HashPassword(testPassword)
		if err != nil {
			t.Fatalf("生成口令哈希失败: %v", err)
		}
		hashVal = v
	})
	return hashVal
}

func newUser(t *testing.T, db *gorm.DB, username string) *model.User {
	t.Helper()
	u := &model.User{
		Username: username, Nickname: username, Password: testPasswordHash(t),
		Status: model.StatusEnabled, Locale: "zh-CN", Timezone: "Asia/Shanghai",
	}
	mustCreate(t, db, u)
	return u
}

// grantRole 造一个启用角色，并挂一条带权限点的菜单，用于验证登录态里的角色与权限。
func grantRole(t *testing.T, db *gorm.DB, u *model.User, code, perm string) {
	t.Helper()
	r := &model.Role{Code: code, Name: code, Status: model.StatusEnabled, DataScope: model.DataScopeSelf}
	mustCreate(t, db, r)
	mustCreate(t, db, &model.UserRole{UserID: u.ID, RoleID: r.ID})
	m := &model.Menu{Name: perm, Perm: perm, Status: model.StatusEnabled}
	mustCreate(t, db, m)
	mustCreate(t, db, &model.RoleMenu{RoleID: r.ID, MenuID: m.ID})
}

func meta() ClientMeta {
	return ClientMeta{IP: "10.0.0.1", UA: "Mozilla/5.0 (Macintosh)", Browser: "Chrome", OS: "macOS"}
}

func wantCode(t *testing.T, err error, code int) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望错误码 %d，实际 nil", code)
	}
	e := errs.From(err)
	if e == nil {
		t.Fatalf("错误不是 *errs.Error: %v", err)
	}
	if e.Code != code {
		t.Fatalf("错误码 = %d（%s），期望 %d", e.Code, e.Message, code)
	}
}

func wantOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("期望成功，实际: %v", err)
	}
}

func loginLogs(t *testing.T, db *gorm.DB) []model.LoginLog {
	t.Helper()
	var rows []model.LoginLog
	if err := db.Order("created_at").Find(&rows).Error; err != nil {
		t.Fatalf("读登录日志失败: %v", err)
	}
	return rows
}

// enableTOTP 把用户置为已开两步验证，返回明文密钥与当前动态码。
func enableTOTP(t *testing.T, h *harness, u *model.User) (string, string) {
	t.Helper()
	secret, _, err := authn.GenerateTOTP("Tenon", u.Username)
	if err != nil {
		t.Fatalf("生成 TOTP 密钥失败: %v", err)
	}
	enc, err := crypto.Encrypt(secret, h.cfg.Security.DataEncryptKey)
	if err != nil {
		t.Fatalf("加密 TOTP 密钥失败: %v", err)
	}
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).
		Updates(map[string]any{"totp_secret": enc, "totp_enabled": true}).Error; err != nil {
		t.Fatalf("写入 TOTP 失败: %v", err)
	}
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatalf("生成动态码失败: %v", err)
	}
	return secret, code
}

// ---------------------------------------------------------------- 登录

func TestLoginSuccessWritesSessionAndStats(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "alice")
	grantRole(t, h.db, u, "ops", "user:list")

	pair, info, err := h.Login(ctx, &LoginInput{Username: "alice", Password: testPassword}, meta())
	wantOK(t, err)
	if pair.AccessToken == "" || pair.RefreshToken == "" || pair.TokenType != "Bearer" {
		t.Fatalf("令牌对不完整: %+v", pair)
	}
	if pair.ExpiresIn <= 0 || pair.ExpiresIn > int64((15*time.Minute).Seconds()) {
		t.Fatalf("ExpiresIn 不合理: %d", pair.ExpiresIn)
	}

	// 登录态要带上角色与权限点，前端据此渲染菜单与按钮。
	if len(info.Roles) != 1 || info.Roles[0] != "ops" {
		t.Fatalf("角色未带出: %+v", info.Roles)
	}
	if len(info.Perms) != 1 || info.Perms[0] != "user:list" {
		t.Fatalf("权限点未带出: %+v", info.Perms)
	}
	if info.LastLoginAt != "" {
		t.Fatal("首次登录时 lastLoginAt 应仍是空串，不能回填成刚写入的时间")
	}

	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.LoginCount != 1 || got.LastLoginAt == nil || got.LastLoginIP != "10.0.0.1" {
		t.Fatalf("登录统计未更新: count=%d lastAt=%v ip=%s", got.LoginCount, got.LastLoginAt, got.LastLoginIP)
	}

	logs := loginLogs(t, h.db)
	if len(logs) != 1 || logs[0].Status != 1 || logs[0].UserID != u.ID || logs[0].IP != "10.0.0.1" {
		t.Fatalf("登录日志不符: %+v", logs)
	}
}

func TestLoginRejectsBadCredentialsAndLocksAccount(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "bob")

	// 用户名不存在与密码错误对外都是同一句话，避免泄漏账号是否存在。
	_, _, err := h.Login(ctx, &LoginInput{Username: "nobody", Password: testPassword}, meta())
	wantCode(t, err, errs.CodeUnauthorized)
	_, _, err = h.Login(ctx, &LoginInput{Username: "bob", Password: "WrongPass1"}, meta())
	wantCode(t, err, errs.CodeUnauthorized)

	// 前两次失败已计数（含用户名不存在那次用的是另一个 key，不影响 bob）。
	if _, _, err = h.Login(ctx, &LoginInput{Username: "bob", Password: "WrongPass2"}, meta()); err == nil {
		t.Fatal("第二次密码错误应仍被拒")
	}
	if _, _, err = h.Login(ctx, &LoginInput{Username: "bob", Password: "WrongPass3"}, meta()); err == nil {
		t.Fatal("第三次密码错误应仍被拒")
	}

	// 达到 MaxLoginFail=3 后即便密码正确也要拒绝，且返回锁定而不是「密码错误」。
	_, _, err = h.Login(ctx, &LoginInput{Username: "bob", Password: testPassword}, meta())
	wantCode(t, err, errs.CodeAccountLocked)

	// 失败日志逐条落库，状态为 0；锁定期间那次不再写（没有真的校验凭据）。
	// 用户名不存在的那次也要留痕，但 UserID 为空——事后排查「撞库」全靠它。
	var bobFails, unknownFails int
	for _, l := range loginLogs(t, h.db) {
		if l.Status != 0 {
			t.Fatalf("锁定期间不应出现成功日志: %+v", l)
		}
		switch l.Username {
		case "bob":
			bobFails++
		case "nobody":
			unknownFails++
			if l.UserID != "" {
				t.Fatalf("账号不存在时不该带 UserID: %+v", l)
			}
		}
	}
	if bobFails != 3 || unknownFails != 1 {
		t.Fatalf("失败日志条数不符: bob=%d nobody=%d", bobFails, unknownFails)
	}

	// 解锁（等锁过期或管理端清计数）后能正常登录，且计数被清零。
	h.clearFail(ctx, "bob", meta().IP)
	pair, _, err := h.Login(ctx, &LoginInput{Username: "bob", Password: testPassword}, meta())
	wantOK(t, err)
	if pair.AccessToken == "" {
		t.Fatal("解锁后应能签发令牌")
	}
	if locked, _ := h.failureState(ctx, "bob", meta().IP); locked {
		t.Fatal("成功登录后失败计数应清零")
	}
	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.LoginCount != 1 {
		t.Fatalf("成功登录次数应为 1，实际 %d", got.LoginCount)
	}
}

func TestLoginRejectsDisabledUser(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "carol")
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).
		Update("status", model.StatusDisabled).Error; err != nil {
		t.Fatalf("禁用用户失败: %v", err)
	}

	_, _, err := h.Login(ctx, &LoginInput{Username: "carol", Password: testPassword}, meta())
	wantCode(t, err, errs.CodeForbidden)

	logs := loginLogs(t, h.db)
	if len(logs) != 1 || logs[0].Status != 0 || !strings.Contains(logs[0].Message, "禁用") {
		t.Fatalf("禁用账号的失败日志不符: %+v", logs)
	}
}

func TestLoginCaptcha(t *testing.T) {
	h := newHarness(t, func(c *config.Config) { c.Security.CaptchaEnabled = true })
	ctx := context.Background()
	newUser(t, h.db, "dave")

	_, _, err := h.Login(ctx, &LoginInput{Username: "dave", Password: testPassword}, meta())
	wantCode(t, err, errs.CodeBadRequest)

	// 用真实验证码走一遍：cacheStore 把答案存在 captcha:<id>，测试直接读出来。
	id, _, err := h.captcha.Generate()
	if err != nil {
		t.Fatalf("生成验证码失败: %v", err)
	}
	raw, err := h.cache.Get(ctx, "captcha:"+id)
	if err != nil {
		t.Fatalf("读验证码答案失败: %v", err)
	}
	answer := string(raw)

	_, _, err = h.Login(ctx, &LoginInput{Username: "dave", Password: testPassword,
		CaptchaID: id, CaptchaCode: answer}, meta())
	wantOK(t, err)

	// 登录成功后验证码即作废，不能重复使用。
	if _, err := h.cache.Get(ctx, "captcha:"+id); err == nil {
		t.Fatal("登录成功后验证码应被丢弃")
	}
}

func TestLoginCaptchaKeptForSecondFactor(t *testing.T) {
	h := newHarness(t, func(c *config.Config) { c.Security.CaptchaEnabled = true })
	ctx := context.Background()
	u := newUser(t, h.db, "erin")
	_, code := enableTOTP(t, h, u)

	id, _, err := h.captcha.Generate()
	if err != nil {
		t.Fatalf("生成验证码失败: %v", err)
	}
	raw, _ := h.cache.Get(ctx, "captcha:"+id)
	answer := string(raw)

	// 第一步只验密码：要求补动态码，此时验证码必须保留，
	// 否则第二次提交会因为验证码已消失而永远登不进去。
	_, _, err = h.Login(ctx, &LoginInput{Username: "erin", Password: testPassword,
		CaptchaID: id, CaptchaCode: answer}, meta())
	wantCode(t, err, CodeTOTPRequired)
	if _, err := h.cache.Get(ctx, "captcha:"+id); err != nil {
		t.Fatal("需要补两步验证时验证码不应被消费")
	}

	_, info, err := h.Login(ctx, &LoginInput{Username: "erin", Password: testPassword,
		CaptchaID: id, CaptchaCode: answer, TOTPCode: code}, meta())
	wantOK(t, err)
	if info.Username != "erin" {
		t.Fatalf("登录用户不符: %+v", info)
	}
}

func TestLoginSecondFactorErrors(t *testing.T) {
	// 这条用例会连错几次第二因子，放宽锁定阈值以免中途被锁。
	h := newHarness(t, func(c *config.Config) { c.Security.MaxLoginFail = 10 })
	ctx := context.Background()
	u := newUser(t, h.db, "frank")
	_, code := enableTOTP(t, h, u)

	// 不填任何第二因子：要返回专门的业务码，前端据此弹出输入框，
	// 而不是把它当成「密码错误」直接退登录。
	_, _, err := h.Login(ctx, &LoginInput{Username: "frank", Password: testPassword}, meta())
	wantCode(t, err, CodeTOTPRequired)

	_, _, err = h.Login(ctx, &LoginInput{Username: "frank", Password: testPassword,
		TOTPCode: "000000"}, meta())
	wantCode(t, err, CodeTOTPInvalid)

	// 错误的恢复码：格式对但不存在。
	_, _, err = h.Login(ctx, &LoginInput{Username: "frank", Password: testPassword,
		RecoveryCode: "AAAAA-AAAAA"}, meta())
	wantCode(t, err, CodeRecoveryInvalid)

	// 格式不对的恢复码同样是恢复码错误，不应回落到动态码分支。
	_, _, err = h.Login(ctx, &LoginInput{Username: "frank", Password: testPassword,
		RecoveryCode: "12345"}, meta())
	wantCode(t, err, CodeRecoveryInvalid)

	_, _, err = h.Login(ctx, &LoginInput{Username: "frank", Password: testPassword,
		TOTPCode: code}, meta())
	wantOK(t, err)
}

func TestLoginRecoveryCodeConsumedOnce(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "grace")
	secret, code := enableTOTP(t, h, u)
	_ = secret

	out, err := h.RegenerateRecoveryCodes(ctx, u.ID, code)
	wantOK(t, err)
	if len(out.RecoveryCodes) != authn.RecoveryCodeCount {
		t.Fatalf("恢复码数量应为 %d，实际 %d", authn.RecoveryCodeCount, len(out.RecoveryCodes))
	}
	rc := out.RecoveryCodes[0]

	_, _, err = h.Login(ctx, &LoginInput{Username: "grace", Password: testPassword,
		RecoveryCode: rc}, meta())
	wantOK(t, err)

	// 同一个恢复码只能用一次，第二次必须拒绝。
	_, _, err = h.Login(ctx, &LoginInput{Username: "grace", Password: testPassword,
		RecoveryCode: rc}, meta())
	wantCode(t, err, CodeRecoveryInvalid)
}

func TestLoginSingleSessionRevokesPrevious(t *testing.T) {
	h := newHarness(t, func(c *config.Config) { c.Security.SessionSingle = true })
	ctx := context.Background()
	newUser(t, h.db, "heidi")

	first, _, err := h.Login(ctx, &LoginInput{Username: "heidi", Password: testPassword}, meta())
	wantOK(t, err)
	firstSID := sessionIDFromToken(t, h, first.AccessToken)

	_, _, err = h.Login(ctx, &LoginInput{Username: "heidi", Password: testPassword}, meta())
	wantOK(t, err)

	// 只允许一处登录：前一个会话必须被吊销，否则「互踢」形同虚设。
	var old model.Session
	if err := h.db.First(&old, "id = ?", firstSID).Error; err != nil {
		t.Fatalf("读旧会话失败: %v", err)
	}
	if !old.Revoked {
		t.Fatal("开启单会话后，旧会话应被吊销")
	}
	if ok, _ := h.ValidateSession(ctx, firstSID, old.UserID); ok {
		t.Fatal("旧会话不应再通过校验")
	}
}

func TestSignIn(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "ivan")

	// 已禁用的账号不能由第三方登录绕过校验签发会话。
	disabled := &model.User{Username: "judy", Nickname: "judy", Status: model.StatusDisabled}
	mustCreate(t, h.db, disabled)
	_, _, err := h.SignIn(ctx, disabled, meta())
	wantCode(t, err, errs.CodeForbidden)

	pair, info, err := h.SignIn(ctx, u, meta())
	wantOK(t, err)
	if pair.AccessToken == "" || info.ID != u.ID {
		t.Fatalf("签发结果不符: pair=%+v info=%+v", pair, info)
	}
	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.LoginCount != 1 {
		t.Fatalf("SignIn 也应累计登录次数，实际 %d", got.LoginCount)
	}
}

// sessionIDFromToken 从访问令牌里取会话号：Claims 的 ID 就是 SessionID。
func sessionIDFromToken(t *testing.T, h *harness, token string) string {
	t.Helper()
	c, err := h.jwt.Parse(token)
	if err != nil {
		t.Fatalf("解析令牌失败: %v", err)
	}
	return c.SessionID
}

// ---------------------------------------------------------------- 刷新令牌

func TestRefreshRotatesToken(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	newUser(t, h.db, "karl")

	first, _, err := h.Login(ctx, &LoginInput{Username: "karl", Password: testPassword}, meta())
	wantOK(t, err)

	// 刷新有效期由这里对外暴露（第三方登录写 Cookie 用），必须与配置一致。
	if h.RefreshTTL() != time.Hour {
		t.Fatalf("RefreshTTL 应为 1h，实际 %v", h.RefreshTTL())
	}

	second, err := h.Refresh(ctx, first.RefreshToken)
	wantOK(t, err)
	if second.RefreshToken == first.RefreshToken {
		t.Fatal("刷新令牌必须轮换，不能原样返回")
	}
	if second.AccessToken == "" || second.ExpiresIn <= 0 {
		t.Fatalf("新令牌对不完整: %+v", second)
	}

	// 旧刷新令牌立即失效：并发重放时只有一个能成功。
	_, err = h.Refresh(ctx, first.RefreshToken)
	wantCode(t, err, errs.CodeTokenInvalid)

	// 新令牌可继续使用。
	if _, err := h.Refresh(ctx, second.RefreshToken); err != nil {
		t.Fatalf("新刷新令牌应可用: %v", err)
	}
}

func TestRefreshRejectsBadTokens(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "lily")

	_, err := h.Refresh(ctx, "")
	wantCode(t, err, errs.CodeUnauthorized)

	// 查不到会话的令牌：可能已被轮换或伪造，统一按无效应答。
	_, err = h.Refresh(ctx, "no-such-token")
	wantCode(t, err, errs.CodeTokenInvalid)

	// 已过期：即便会话还在也要拒绝，并给出「过期」而不是「无效」，
	// 前端据此提示重新登录而不是静默重试。
	mustCreate(t, h.db, &model.Session{
		ID: "sess-expired", UserID: u.ID, RefreshHash: crypto.SHA256("expired-token"),
		ExpiresAt: time.Now().Add(-time.Minute), LastSeenAt: time.Now().Add(-time.Hour),
	})
	_, err = h.Refresh(ctx, "expired-token")
	wantCode(t, err, errs.CodeTokenExpired)

	// 已吊销。
	mustCreate(t, h.db, &model.Session{
		ID: "sess-revoked", UserID: u.ID, RefreshHash: crypto.SHA256("revoked-token"),
		ExpiresAt: time.Now().Add(time.Hour), Revoked: true,
	})
	_, err = h.Refresh(ctx, "revoked-token")
	wantCode(t, err, errs.CodeTokenInvalid)

	// 会话存在但用户已被删除。
	mustCreate(t, h.db, &model.Session{
		ID: "sess-ghost", UserID: "ghost", RefreshHash: crypto.SHA256("ghost-token"),
		ExpiresAt: time.Now().Add(time.Hour),
	})
	_, err = h.Refresh(ctx, "ghost-token")
	wantCode(t, err, errs.CodeTokenInvalid)

	// 会话存在但账号被禁用：不再续期。
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).
		Update("status", model.StatusDisabled).Error; err != nil {
		t.Fatalf("禁用用户失败: %v", err)
	}
	mustCreate(t, h.db, &model.Session{
		ID: "sess-disabled", UserID: u.ID, RefreshHash: crypto.SHA256("disabled-token"),
		ExpiresAt: time.Now().Add(time.Hour),
	})
	_, err = h.Refresh(ctx, "disabled-token")
	wantCode(t, err, errs.CodeForbidden)
}

// ---------------------------------------------------------------- 会话

func TestLogoutAndValidateSession(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "mona")

	// 空会话号直接成功：没有会话可吊销，不应报错。
	wantOK(t, h.Logout(ctx, ""))

	pair, _, err := h.Login(ctx, &LoginInput{Username: "mona", Password: testPassword}, meta())
	wantOK(t, err)
	sid := sessionIDFromToken(t, h, pair.AccessToken)

	// 签发时已写入缓存，命中即通过。
	if ok, err := h.ValidateSession(ctx, sid, u.ID); err != nil || !ok {
		t.Fatalf("会话应有效: ok=%v err=%v", ok, err)
	}
	// 会话号对但用户不匹配：可能是拼出来的令牌，必须拒绝。
	if ok, _ := h.ValidateSession(ctx, sid, "other-user"); ok {
		t.Fatal("用户不匹配时应判定无效")
	}
	// 空会话号放行（内部调用不带会话的场景）。
	if ok, err := h.ValidateSession(ctx, "", u.ID); err != nil || !ok {
		t.Fatalf("空会话号应直接通过: ok=%v err=%v", ok, err)
	}

	// 缓存丢了要回源数据库，并把结论重新写回缓存。
	if err := h.cache.Delete(ctx, "sess:"+sid); err != nil {
		t.Fatalf("删缓存失败: %v", err)
	}
	if ok, _ := h.ValidateSession(ctx, sid, u.ID); !ok {
		t.Fatal("缓存在时缺了也要能回源通过")
	}
	if _, err := h.cache.Get(ctx, "sess:"+sid); err != nil {
		t.Fatal("回源通过后应重新写回缓存")
	}

	// 登出后缓存与数据库双双失效。
	wantOK(t, h.Logout(ctx, sid))
	if ok, _ := h.ValidateSession(ctx, sid, u.ID); ok {
		t.Fatal("登出后不应通过校验")
	}
	var sess model.Session
	if err := h.db.First(&sess, "id = ?", sid).Error; err != nil {
		t.Fatalf("读会话失败: %v", err)
	}
	if !sess.Revoked {
		t.Fatal("登出必须把会话标记为已吊销")
	}

	// 过期会话即便没吊销也要判无效。
	mustCreate(t, h.db, &model.Session{
		ID: "sess-old", UserID: u.ID, ExpiresAt: time.Now().Add(-time.Hour),
	})
	if ok, _ := h.ValidateSession(ctx, "sess-old", u.ID); ok {
		t.Fatal("过期会话应判无效")
	}
	// 不存在的会话。
	if ok, _ := h.ValidateSession(ctx, "no-such-session", u.ID); ok {
		t.Fatal("不存在的会话应判无效")
	}
}

func TestSessionsAndRevokeSession(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "nina")

	first, _, err := h.Login(ctx, &LoginInput{Username: "nina", Password: testPassword}, meta())
	wantOK(t, err)
	currentID := sessionIDFromToken(t, h, first.AccessToken)
	_, _, err = h.Login(ctx, &LoginInput{Username: "nina", Password: testPassword}, meta())
	wantOK(t, err)

	// 过期与已吊销的会话不该出现在在线列表里。
	mustCreate(t, h.db, &model.Session{ID: "sess-x", UserID: u.ID,
		ExpiresAt: time.Now().Add(-time.Hour)})
	mustCreate(t, h.db, &model.Session{ID: "sess-y", UserID: u.ID,
		ExpiresAt: time.Now().Add(time.Hour), Revoked: true})

	list, err := h.Sessions(ctx, u.ID, currentID)
	wantOK(t, err)
	if len(list) != 2 {
		t.Fatalf("在线会话应为 2 个，实际 %d", len(list))
	}
	var marked int
	for _, s := range list {
		if s.ID == "sess-x" || s.ID == "sess-y" {
			t.Fatalf("过期或已吊销的会话不该出现: %+v", s)
		}
		if s.Current {
			marked++
			if s.ID != currentID {
				t.Fatalf("当前标记打错了会话: %s", s.ID)
			}
		}
	}
	if marked != 1 {
		t.Fatalf("应恰好一个会话被标记为当前，实际 %d", marked)
	}

	// 别人的会话踢不动，按「不存在」处理。
	other := newUser(t, h.db, "oscar")
	_, _, err = h.Login(ctx, &LoginInput{Username: "oscar", Password: testPassword}, meta())
	wantOK(t, err)
	var otherSess model.Session
	if err := h.db.First(&otherSess, "user_id = ?", other.ID).Error; err != nil {
		t.Fatalf("读他人会话失败: %v", err)
	}
	err = h.RevokeSession(ctx, u.ID, otherSess.ID)
	wantCode(t, err, errs.CodeNotFound)

	wantOK(t, h.RevokeSession(ctx, u.ID, currentID))
	if ok, _ := h.ValidateSession(ctx, currentID, u.ID); ok {
		t.Fatal("被踢下线的会话不应再有效")
	}
	wantCode(t, h.RevokeSession(ctx, u.ID, "no-such"), errs.CodeNotFound)
}

// ---------------------------------------------------------------- 个人资料

func TestProfile(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "paul")
	h.menus.perms = []string{"dashboard:view"}
	h.menus.menus = []*model.Menu{{Name: "首页", Perm: "dashboard:view"}}

	_, err := h.Profile(ctx, &authn.Identity{UserID: "ghost"})
	wantCode(t, err, errs.CodeNotFound)

	// 部门名要带出来，个人中心要显示「我属于哪个部门」。
	dept := &model.Dept{Name: "研发部"}
	mustCreate(t, h.db, dept)
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).
		Update("dept_id", dept.ID).Error; err != nil {
		t.Fatalf("设置部门失败: %v", err)
	}

	p, err := h.Profile(ctx, &authn.Identity{UserID: u.ID, SessionID: "sess-1"})
	wantOK(t, err)
	if p.User.DeptName != "研发部" || p.User.SessionID != "sess-1" {
		t.Fatalf("资料字段不符: %+v", p.User)
	}
	if len(p.Menus) != 1 || p.Menus[0].Name != "首页" {
		t.Fatalf("菜单未透传: %+v", p.Menus)
	}
	if !p.Editable.Avatar || !p.Editable.Nickname || !p.Editable.Email || !p.Editable.Phone {
		t.Fatalf("默认应开放全部资料自助修改: %+v", p.Editable)
	}
	h.SetSysConfig(stubSysConfig{"profile.avatar_editable": "false", "profile.email_editable": "false"})
	p, err = h.Profile(ctx, &authn.Identity{UserID: u.ID, SessionID: "sess-1"})
	wantOK(t, err)
	if p.Editable.Avatar || p.Editable.Email || !p.Editable.Nickname {
		t.Fatalf("资料可编辑范围应跟随配置: %+v", p.Editable)
	}
	h.SetSysConfig(nil)
	if len(p.User.Perms) != 1 || p.User.Perms[0] != "dashboard:view" {
		t.Fatalf("权限点应取菜单模块的结果: %+v", p.User.Perms)
	}

	// 超管拿到通配权限，不再逐条列。
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).
		Update("is_super", true).Error; err != nil {
		t.Fatalf("设置超管失败: %v", err)
	}
	p, err = h.Profile(ctx, &authn.Identity{UserID: u.ID})
	wantOK(t, err)
	if len(p.User.Perms) != 1 || p.User.Perms[0] != "*" {
		t.Fatalf("超管权限应为 *: %+v", p.User.Perms)
	}

	// 开了两步验证才统计剩余恢复码。
	_, code := enableTOTP(t, h, u)
	out, err := h.RegenerateRecoveryCodes(ctx, u.ID, code)
	wantOK(t, err)
	p, err = h.Profile(ctx, &authn.Identity{UserID: u.ID})
	wantOK(t, err)
	if p.User.RecoveryCodesLeft != len(out.RecoveryCodes) {
		t.Fatalf("剩余恢复码应为 %d，实际 %d", len(out.RecoveryCodes), p.User.RecoveryCodesLeft)
	}

	// 菜单模块出错要原样上抛，不能拿半份数据冒充成功。
	h.menus.err = errs.Internal("菜单服务不可用")
	_, err = h.Profile(ctx, &authn.Identity{UserID: u.ID})
	wantCode(t, err, errs.CodeInternal)
}

func strPtr(s string) *string { return &s }
func i8Ptr(v int8) *int8      { return &v }

// stubSysConfig 模拟系统参数读取；未设置的键按默认值处理。
type stubSysConfig map[string]string

func (s stubSysConfig) Get(_ context.Context, key string) (string, bool) {
	v, ok := s[key]
	return v, ok
}

func TestUpdateProfile(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "quinn")

	// 全空：明确拒绝，而不是静默成功。
	wantCode(t, h.UpdateProfile(ctx, u.ID, &UpdateProfileInput{}), errs.CodeBadRequest)
	// 不存在的用户：404。
	wantCode(t, h.UpdateProfile(ctx, "ghost", &UpdateProfileInput{Nickname: strPtr("x")}), errs.CodeNotFound)

	wantOK(t, h.UpdateProfile(ctx, u.ID, &UpdateProfileInput{
		Nickname: strPtr("Quinn Q"), RealName: strPtr("曲恩"), Email: strPtr("Q@Example.com"),
		Phone: strPtr("13800001111"), Avatar: strPtr("/a.png"), Gender: i8Ptr(1),
	}))

	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.Nickname != "Quinn Q" || got.RealName != "曲恩" || got.Email != "q@example.com" ||
		got.Phone != "13800001111" || got.Avatar != "/a.png" || got.Gender != 1 {
		t.Fatalf("资料未更新: %+v", got)
	}

	// 关掉昵称/邮箱后：改这些字段 403；改未提交字段或同值不误伤。
	h.SetSysConfig(stubSysConfig{"profile.nickname_editable": "false", "profile.email_editable": "false"})
	wantCode(t, h.UpdateProfile(ctx, u.ID, &UpdateProfileInput{Nickname: strPtr("nope")}), errs.CodeForbidden)
	wantCode(t, h.UpdateProfile(ctx, u.ID, &UpdateProfileInput{Email: strPtr("new@example.com")}), errs.CodeForbidden)
	wantOK(t, h.UpdateProfile(ctx, u.ID, &UpdateProfileInput{Nickname: strPtr("Quinn Q")}))
	wantOK(t, h.UpdateProfile(ctx, u.ID, &UpdateProfileInput{Phone: strPtr("13900002222")}))
	h.SetSysConfig(nil)

	// 空昵称/非法头像地址在校验层拦下，不落库。
	wantCode(t, h.UpdateProfile(ctx, u.ID, &UpdateProfileInput{Nickname: strPtr("  ")}), errs.CodeBadRequest)
	wantCode(t, h.UpdateProfile(ctx, u.ID, &UpdateProfileInput{Avatar: strPtr("javascript:alert(1)")}), errs.CodeBadRequest)
}

func TestUpdatePreferences(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "rita")

	// 非法时区拒绝，且其余字段也不落库（避免半改）。
	err := h.UpdatePreferences(ctx, u.ID, &UpdatePreferencesInput{
		Locale: "en", Timezone: "Mars/Olympus",
	})
	wantCode(t, err, errs.CodeBadRequest)

	// 只改语言与主题，时区留空表示不动。
	theme := `{"color":"#FF0000"}`
	wantOK(t, h.UpdatePreferences(ctx, u.ID, &UpdatePreferencesInput{Locale: "en", Theme: &theme}))

	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.Locale != "en" || got.Timezone != "Asia/Shanghai" {
		t.Fatalf("偏好更新不符: locale=%s tz=%s", got.Locale, got.Timezone)
	}
	if !strings.Contains(got.Theme, `"#ff0000"`) {
		t.Fatalf("主题应归一成小写十六进制: %s", got.Theme)
	}

	// 空串 = 清除个人外观，回落到系统默认；这是「恢复默认」唯一的通路，
	// 不能被 omitempty 或「跳过空值」的逻辑吞掉。
	empty := ""
	wantOK(t, h.UpdatePreferences(ctx, u.ID, &UpdatePreferencesInput{Theme: &empty}))
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.Theme != "" {
		t.Fatalf("空串应清空主题，实际 %q", got.Theme)
	}

	// 坏 JSON 拒绝。
	bad := "{not json"
	wantCode(t, h.UpdatePreferences(ctx, u.ID, &UpdatePreferencesInput{Theme: &bad}), errs.CodeBadRequest)

	// 什么都没给：直接成功且不写库（nil 表示不改）。
	wantOK(t, h.UpdatePreferences(ctx, u.ID, &UpdatePreferencesInput{}))
}

// ---------------------------------------------------------------- 改密与口令策略

func TestChangePassword(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "sam")

	err := h.ChangePassword(ctx, "ghost", "s1", &ChangePasswordInput{
		OldPassword: testPassword, NewPassword: "NewPassw0rd",
	})
	wantCode(t, err, errs.CodeNotFound)

	// 两个会话：改密后除当前会话外其余都要被踢下线。
	pair1, _, err := h.Login(ctx, &LoginInput{Username: "sam", Password: testPassword}, meta())
	wantOK(t, err)
	currentSID := sessionIDFromToken(t, h, pair1.AccessToken)
	pair2, _, err := h.Login(ctx, &LoginInput{Username: "sam", Password: testPassword}, meta())
	wantOK(t, err)
	otherSID := sessionIDFromToken(t, h, pair2.AccessToken)
	if currentSID == otherSID {
		t.Fatal("两次登录应产生不同会话")
	}

	wantCode(t, h.ChangePassword(ctx, u.ID, currentSID, &ChangePasswordInput{
		OldPassword: "WrongPass1", NewPassword: "NewPassw0rd",
	}), errs.CodeBadRequest)
	wantCode(t, h.ChangePassword(ctx, u.ID, currentSID, &ChangePasswordInput{
		OldPassword: testPassword, NewPassword: testPassword,
	}), errs.CodeBadRequest)
	wantCode(t, h.ChangePassword(ctx, u.ID, currentSID, &ChangePasswordInput{
		OldPassword: testPassword, NewPassword: "short",
	}), errs.CodeBadRequest)

	wantOK(t, h.ChangePassword(ctx, u.ID, currentSID, &ChangePasswordInput{
		OldPassword: testPassword, NewPassword: "NewPassw0rd",
	}))

	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if !authn.CheckPassword(got.Password, "NewPassw0rd") || authn.CheckPassword(got.Password, testPassword) {
		t.Fatal("口令未按新值落库")
	}

	var other model.Session
	if err := h.db.First(&other, "id = ?", otherSID).Error; err != nil {
		t.Fatalf("读其它会话失败: %v", err)
	}
	if !other.Revoked {
		t.Fatal("改密后其它会话必须被吊销")
	}
	var current model.Session
	if err := h.db.First(&current, "id = ?", currentSID).Error; err != nil {
		t.Fatalf("读当前会话失败: %v", err)
	}
	if !current.Revoked {
		// 改密的语义是「凭据变了」，旧令牌必须立即失效，包括发起改密的这一条；
		// 只踢其它会话会留下一个 TTL 内仍可用的旧令牌，等于没改。
		t.Fatal("改密后当前会话也必须失效")
	}

	// 新密码可以登录，旧密码不行。
	_, _, err = h.Login(ctx, &LoginInput{Username: "sam", Password: testPassword}, meta())
	wantCode(t, err, errs.CodeUnauthorized)
	_, _, err = h.Login(ctx, &LoginInput{Username: "sam", Password: "NewPassw0rd"}, meta())
	wantOK(t, err)
}

func TestPasswordPolicy(t *testing.T) {
	ctx := context.Background()

	weak := newHarness(t, func(c *config.Config) {
		c.Security.PasswordMinLen = 4 // 低于 8 时按 8 执行，不能放宽
		c.Security.PasswordStrength = 1
	})
	wantCode(t, weak.ValidatePassword(ctx, "abc1234"), errs.CodeBadRequest)
	wantOK(t, weak.ValidatePassword(ctx, "abcdefgh"))

	medium := newHarness(t) // strength 2：字母 + 数字
	wantCode(t, medium.ValidatePassword(ctx, "abcdefgh"), errs.CodeBadRequest)
	wantCode(t, medium.ValidatePassword(ctx, "12345678"), errs.CodeBadRequest)
	wantOK(t, medium.ValidatePassword(ctx, "abcd1234"))
	wantOK(t, medium.ValidatePassword(ctx, "Abcd1234"))

	strong := newHarness(t, func(c *config.Config) { c.Security.PasswordStrength = 3 })
	wantCode(t, strong.ValidatePassword(ctx, "Abcd1234"), errs.CodeBadRequest)
	wantOK(t, strong.ValidatePassword(ctx, "Abcd1234!"))
}

// ---------------------------------------------------------------- 两步验证

func TestSetupTOTP(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "tina")

	_, err := h.SetupTOTP(ctx, "ghost")
	wantCode(t, err, errs.CodeNotFound)

	out, err := h.SetupTOTP(ctx, u.ID)
	wantOK(t, err)
	if out.Secret == "" || !strings.HasPrefix(out.URL, "otpauth://totp/") {
		t.Fatalf("密钥与链接不完整: %+v", out)
	}
	if !strings.HasPrefix(out.QRCode, "data:image/png;base64,") {
		t.Fatalf("二维码应是 data URI，实际: %.32s", out.QRCode)
	}

	// 只写密钥、不置 enabled：必须再提一次动态码，确认认证器已添加成功。
	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.TOTPEnabled || got.TOTPSecret == "" {
		t.Fatalf("初始化阶段不该启用: enabled=%v secret=%q", got.TOTPEnabled, got.TOTPSecret)
	}
	// 密钥必须加密落库，不能明文存。
	plain, err := crypto.Decrypt(got.TOTPSecret, h.cfg.Security.DataEncryptKey)
	wantOK(t, err)
	if plain != out.Secret {
		t.Fatal("落库的密钥解密后应与返回的一致")
	}

	// 已开启后不允许再生成：否则任何已登录会话都能悄悄换绑认证器。
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).
		Update("totp_enabled", true).Error; err != nil {
		t.Fatalf("置启用失败: %v", err)
	}
	_, err = h.SetupTOTP(ctx, u.ID)
	wantCode(t, err, errs.CodeConflict)
}

func TestEnableTOTP(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "uma")

	_, err := h.EnableTOTP(ctx, "ghost", "123456")
	wantCode(t, err, errs.CodeNotFound)

	// 还没拿密钥就开始校验：提示先获取，而不是「验证码错误」。
	_, err = h.EnableTOTP(ctx, u.ID, "123456")
	wantCode(t, err, errs.CodeBadRequest)

	setup, err := h.SetupTOTP(ctx, u.ID)
	wantOK(t, err)

	// 密钥密文被破坏时按内部错误处理，不能当成验证码错误放过去。
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).
		Update("totp_secret", "enc:v1:broken").Error; err != nil {
		t.Fatalf("破坏密钥失败: %v", err)
	}
	_, err = h.EnableTOTP(ctx, u.ID, "123456")
	wantCode(t, err, errs.CodeInternal)

	// 还原为正确密钥后密码错一次。
	enc, err := crypto.Encrypt(setup.Secret, h.cfg.Security.DataEncryptKey)
	wantOK(t, err)
	if err := h.db.Model(&model.User{}).Where("id = ?", u.ID).
		Update("totp_secret", enc).Error; err != nil {
		t.Fatalf("写回密钥失败: %v", err)
	}
	_, err = h.EnableTOTP(ctx, u.ID, "000000")
	wantCode(t, err, errs.CodeBadRequest)

	code, err := totp.GenerateCode(setup.Secret, time.Now())
	wantOK(t, err)
	out, err := h.EnableTOTP(ctx, u.ID, code)
	wantOK(t, err)
	if len(out.RecoveryCodes) != authn.RecoveryCodeCount {
		t.Fatalf("恢复码数量不符: %d", len(out.RecoveryCodes))
	}

	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if !got.TOTPEnabled {
		t.Fatal("校验通过后应置为已启用")
	}
	var n int64
	if err := h.db.Model(&model.UserRecoveryCode{}).Where("user_id = ?", u.ID).Count(&n).Error; err != nil {
		t.Fatalf("统计恢复码失败: %v", err)
	}
	if int(n) != authn.RecoveryCodeCount {
		t.Fatalf("恢复码应全部落库，实际 %d", n)
	}
	// 明文恢复码不该进库。
	var row model.UserRecoveryCode
	if err := h.db.First(&row, "user_id = ?", u.ID).Error; err != nil {
		t.Fatalf("读恢复码失败: %v", err)
	}
	if row.CodeHash == out.RecoveryCodes[0] || row.CodeHash == "" {
		t.Fatal("恢复码应哈希存储，不能存明文")
	}

	// 已启用后再启用：冲突。
	_, err = h.EnableTOTP(ctx, u.ID, code)
	wantCode(t, err, errs.CodeConflict)
}

func TestRegenerateRecoveryCodes(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "vera")

	_, err := h.RegenerateRecoveryCodes(ctx, "ghost", "123456")
	wantCode(t, err, errs.CodeNotFound)

	// 没开两步验证就重生成：提示先开启。
	_, err = h.RegenerateRecoveryCodes(ctx, u.ID, "123456")
	wantCode(t, err, errs.CodeBadRequest)

	_, code := enableTOTP(t, h, u)
	_, err = h.RegenerateRecoveryCodes(ctx, u.ID, "000000")
	wantCode(t, err, errs.CodeBadRequest)

	first, err := h.RegenerateRecoveryCodes(ctx, u.ID, code)
	wantOK(t, err)

	// 第二次重生成后旧码全部作废，只剩新的一批。
	second, err := h.RegenerateRecoveryCodes(ctx, u.ID, code)
	wantOK(t, err)
	if first.RecoveryCodes[0] == second.RecoveryCodes[0] {
		t.Fatal("重生成应产生不同的恢复码")
	}
	var n int64
	if err := h.db.Model(&model.UserRecoveryCode{}).Where("user_id = ?", u.ID).Count(&n).Error; err != nil {
		t.Fatalf("统计恢复码失败: %v", err)
	}
	if int(n) != authn.RecoveryCodeCount {
		t.Fatalf("旧恢复码应被清掉，实际留下 %d 条", n)
	}

	// 旧恢复码不能再用来登录。
	_, _, err = h.Login(ctx, &LoginInput{Username: "vera", Password: testPassword,
		RecoveryCode: first.RecoveryCodes[0]}, meta())
	wantCode(t, err, CodeRecoveryInvalid)
}

func TestDisableTOTP(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "wendy")

	err := h.DisableTOTP(ctx, "ghost", "123456")
	wantCode(t, err, errs.CodeNotFound)

	// 本来就没开：幂等成功。
	wantOK(t, h.DisableTOTP(ctx, u.ID, ""))

	secret, code := enableTOTP(t, h, u)
	_ = secret
	wantCode(t, h.DisableTOTP(ctx, u.ID, ""), errs.CodeBadRequest)
	wantCode(t, h.DisableTOTP(ctx, u.ID, "000000"), errs.CodeBadRequest)

	// 恢复码也能关（手机丢了要能自救）。
	out, err := h.RegenerateRecoveryCodes(ctx, u.ID, code)
	wantOK(t, err)
	wantOK(t, h.DisableTOTP(ctx, u.ID, out.RecoveryCodes[0]))

	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.TOTPEnabled || got.TOTPSecret != "" {
		t.Fatalf("关闭后应清空密钥: enabled=%v secret=%q", got.TOTPEnabled, got.TOTPSecret)
	}
	var n int64
	if err := h.db.Model(&model.UserRecoveryCode{}).Where("user_id = ?", u.ID).Count(&n).Error; err != nil {
		t.Fatalf("统计恢复码失败: %v", err)
	}
	if n != 0 {
		t.Fatalf("关闭后恢复码应一并作废，实际还剩 %d 条", n)
	}

	// 用动态码关闭也要能走通。
	_, code2 := enableTOTP(t, h, u)
	wantOK(t, h.DisableTOTP(ctx, u.ID, code2))
}

// 登录日志写不进去（表被删、磁盘满）不能连带登录失败：
// 审计是旁路，宁可少一条记录也不能把人挡在门外。
func TestLoginSurvivesBrokenAuditTable(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	newUser(t, h.db, "xena")
	if err := h.db.Migrator().DropTable(&model.LoginLog{}); err != nil {
		t.Fatalf("删登录日志表失败: %v", err)
	}

	pair, _, err := h.Login(ctx, &LoginInput{Username: "xena", Password: testPassword}, meta())
	wantOK(t, err)
	if pair.AccessToken == "" {
		t.Fatal("审计写失败不应影响签发令牌")
	}
}

// ---------------------------------------------------------------- 风控细节

func TestLockedTTLFallsBackToConfig(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	// 锁定只看 (账号, 来源) 的组合键，所以这里也要往组合键写。
	const ip = "192.0.2.9"
	// 计数已达标但缓存没 TTL（进程内 LRU 可能给 -1）：应回落到配置的锁定时长，
	// 不能因为取不到 TTL 就返回 0 分钟锁（前端会显示「请 1 分钟后再试」但实际 0 分钟）。
	if _, err := h.cache.Incr(ctx, pairFailKey("zoe", ip), 3); err != nil {
		t.Fatalf("写失败计数失败: %v", err)
	}
	locked, ttl := h.failureState(ctx, "zoe", ip)
	if !locked {
		t.Fatal("计数达阈值应判定为锁定")
	}
	if ttl <= 0 || ttl > h.cfg.Security.LockDuration {
		t.Fatalf("TTL 应回落到配置的锁定时长，实际 %v", ttl)
	}

	// 用户名大小写不敏感：登录名大小写混输不该绕过计数。
	if _, err := h.cache.Incr(ctx, pairFailKey("ZOE", ip), 0); err != nil {
		t.Fatalf("写失败计数失败: %v", err)
	}
	if locked, _ := h.failureState(ctx, "zoe", ip); !locked {
		t.Fatal("大小写不同的用户名应共用同一个失败计数")
	}

	// 换一个来源不该继承别人的锁定：这是「锁不到别人」的最直接断言。
	if locked, _ := h.failureState(ctx, "zoe", "198.51.100.7"); locked {
		t.Fatal("其他来源不应被这个组合锁影响")
	}
}

// TestLoginFailLadder 失败阶梯：3 次起要验证码，6 次起要 PoW，8 次才锁定。
//
// 两个关键取舍通过这个用例钉住：
//   - 不再「失败几次就锁」，否则攻击者故意输错别人的用户名就能锁死该账号；
//   - IP 计数不参与锁定（NAT 下一个人被爆破会让整栋楼被锁），只推动人机校验。
func TestLoginFailLadder(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Security.FailCaptchaAfter = 3
		c.Security.FailLockAfter = 8
		c.Security.POWEnabled = true
		c.Security.POWDifficulty = 12
	})
	ctx := context.Background()
	newUser(t, h.db, "ladder")

	login := func() error {
		_, _, err := h.Login(ctx, &LoginInput{Username: "ladder", Password: "WrongPass9"}, meta())
		return err
	}

	// 前两次：只报密码错误，不提任何校验要求
	for i := 0; i < 2; i++ {
		wantCode(t, login(), errs.CodeUnauthorized)
		if v := h.Verification(ctx, "ladder", meta()); v.CaptchaRequired {
			t.Fatalf("失败 %d 次不应要求验证码: %+v", i+1, v)
		}
	}

	// 第三次之后：要求验证码，但仍不锁定
	wantCode(t, login(), errs.CodeUnauthorized)
	v := h.Verification(ctx, "ladder", meta())
	if !v.CaptchaRequired || v.POWRequired {
		t.Fatalf("3 次失败后应只要求验证码: %+v", v)
	}

	// 第 6 次之后：追加 PoW 挑战。
	// 此时不带验证码会被拦在 40000，但它同样计入失败次数——否则攻击者
	// 只要不带验证码就能把风险分卡在阈值上，永远见不到 PoW。
	for i := 0; i < 3; i++ {
		if err := login(); err == nil {
			t.Fatal("未带验证码不应通过")
		}
	}
	v = h.Verification(ctx, "ladder", meta())
	if !v.POWRequired || v.POWChallenge == "" || v.POWDifficulty < 12 {
		t.Fatalf("6 次失败后应下下发 PoW 挑战: %+v", v)
	}

	// 没有 PoW 解答时登录被拒，且提示需要人机校验
	_, _, err := h.Login(ctx, &LoginInput{Username: "ladder", Password: testPassword}, meta())
	if err == nil || !strings.Contains(err.Error(), "人机校验") {
		t.Fatalf("缺少 PoW 应被拒，实际 %v", err)
	}

	// 累计到 8 次才锁定
	for i := 0; i < 2; i++ {
		_ = login()
	}
	locked, _ := h.failureState(ctx, "ladder", meta().IP)
	if !locked {
		t.Fatalf("失败达 %d 次应锁定", h.cfg.Security.FailLockAfter)
	}
}

// TestLockIgnoresOtherAccountsOnSameIP NAT 出口下别人被爆破，不应把自己锁死。
func TestLockIgnoresOtherAccountsOnSameIP(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Security.FailCaptchaAfter = 3
		// 锁定阈值给高：本用例要看的是 IP 维度，对象被锁后就不再计数了
		c.Security.FailLockAfter = 20
	})
	ctx := context.Background()
	newUser(t, h.db, "victim")

	// 同一 IP 上把另一个账号刷到爆
	for i := 0; i < 12; i++ {
		_, _, _ = h.Login(ctx, &LoginInput{Username: "attacker-target", Password: "WrongPass9"}, meta())
	}
	if locked, _ := h.failureState(ctx, "victim", meta().IP); locked {
		t.Fatal("同 IP 的其他账号失败不应锁定本账号")
	}
	// 但该来源会被要求人机校验（IP 折半后仍需达到阈值）
	if v := h.Verification(ctx, "victim", meta()); !v.CaptchaRequired {
		t.Fatal("同一出口的持续失败应触发验证码")
	}
}

// TestAttackerCannotLockVictimAccount 这是「锁定能不能被用来 DoS」的直接回答。
//
// 硬锁只认 (账号, 来源) 组合键：攻击者从自己的 IP 把别人的用户名输错 20 次，
// 被锁的是「他自己这个 IP 登这个账号」，受害者从自己的 IP 用正确密码照常登录，
// 也不会被要求验证码或 PoW。
//
// 旧实现锁在账号上，攻击者只要反复输错就能把账号永久锁死（每补一次失败就重置
// TTL），这是比爆破更便宜的 DoS。
func TestAttackerCannotLockVictimAccount(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Security.FailCaptchaAfter = 3
		c.Security.FailLockAfter = 8
		c.Security.POWEnabled = true
		c.Security.POWDifficulty = 12
	})
	ctx := context.Background()
	newUser(t, h.db, "victim")

	attacker := meta()
	attacker.IP = "203.0.113.66"
	for i := 0; i < 20; i++ {
		_, _, _ = h.Login(ctx, &LoginInput{Username: "victim", Password: "WrongPass9"}, attacker)
	}

	// 攻击者自己的来源被锁住了
	if locked, _ := h.failureState(ctx, "victim", attacker.IP); !locked {
		t.Fatal("攻击者的来源应被锁定")
	}

	// 受害者换自己的 IP：既不被锁，也不该被要求任何校验
	own := meta()
	own.IP = "198.51.100.20"
	if v := h.Verification(ctx, "victim", own); v.CaptchaRequired || v.POWRequired {
		t.Fatalf("受害者不应被攻击者的失败次数波及: %+v", v)
	}
	pair, _, err := h.Login(ctx, &LoginInput{Username: "victim", Password: testPassword}, own)
	wantOK(t, err)
	if pair.AccessToken == "" {
		t.Fatal("受害者应能正常登录")
	}
}

// TestDistributedAttackRaisesBarForAllSources 分布式爆破的兜底：
// 每个 IP 只试一两次时组合键与来源键都到不了阈值，单看来源永远拦不住。
// 账号全域失败到阈值后，所有来源都要过一次 PoW——受害者仍能登录，
// 只是多算一次哈希；攻击者换 IP 也逃不掉。
func TestDistributedAttackRaisesBarForAllSources(t *testing.T) {
	h := newHarness(t, func(c *config.Config) {
		c.Security.FailCaptchaAfter = 3
		c.Security.FailLockAfter = 8
		c.Security.POWEnabled = true
		c.Security.POWDifficulty = 12
	})
	ctx := context.Background()
	newUser(t, h.db, "victim")

	// 模拟大量不同来源各失败一次：账号全域计数到攻击阈值
	for i := 0; i <= h.accountAttackThreshold(); i++ {
		if _, err := h.cache.Incr(ctx, accountFailKey("victim"), 1); err != nil {
			t.Fatalf("写账号全域计数失败: %v", err)
		}
	}

	clean := meta()
	clean.IP = "198.51.100.20"
	v := h.Verification(ctx, "victim", clean)
	if !v.POWRequired || v.POWChallenge == "" {
		t.Fatalf("账号被分布式爆破时所有来源都应要求 PoW: %+v", v)
	}
	// 但仍是「要算一次」而不是「登不进来」：组合键没到锁定阈值
	if locked, _ := h.failureState(ctx, "victim", clean.IP); locked {
		t.Fatal("分布式爆破不该把干净来源锁死")
	}
}

// TestClearFailKeepsSourceCounter 成功登录只清账号相关计数，不清来源计数。
//
// 否则攻击者用自己的合法账号成功登录一次，就能把整个 NAT 出口（几百人）
// 的扫号计数一起抹掉。
func TestClearFailKeepsSourceCounter(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	const ip = "203.0.113.9"

	if _, err := h.cache.Incr(ctx, sourceFailKey(ip), 10); err != nil {
		t.Fatalf("写来源计数失败: %v", err)
	}
	h.clearFail(ctx, "someone", ip)

	if got := h.countKey(ctx, sourceFailKey(ip)); got != 10 {
		t.Fatalf("来源计数不应被单次成功登录清除，实际 %d", got)
	}
	if got := h.countKey(ctx, pairFailKey("someone", ip)); got != 0 {
		t.Fatalf("组合计数应被清除，实际 %d", got)
	}
}
