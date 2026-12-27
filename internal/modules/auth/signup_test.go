package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/errs"
)

func seedUserRole(t *testing.T, h *harness) {
	t.Helper()
	r := &model.Role{Code: "user", Name: "普通用户", Status: model.StatusEnabled, DataScope: model.DataScopeSelf}
	r.ID = "r_user"
	mustCreate(t, h.db, r)
}

func enableSignup(c *config.Config) { c.Security.SelfRegisterEnabled = true }

func TestSignupDisabledByDefault(t *testing.T) {
	h := newHarness(t)
	_, _, err := h.Signup(context.Background(), &SignupInput{Username: "newbie", Password: testPassword}, meta())
	wantCode(t, err, errs.CodeForbidden)
}

func TestSignupCreatesUserWithDefaultRole(t *testing.T) {
	h := newHarness(t, enableSignup)
	seedUserRole(t, h)
	ctx := context.Background()

	pair, info, err := h.Signup(ctx, &SignupInput{
		Username: "newbie", Password: testPassword, Email: "Newbie@Example.com",
	}, meta())
	wantOK(t, err)
	if pair.AccessToken == "" || pair.RefreshToken == "" || info == nil || info.Username != "newbie" {
		t.Fatalf("注册后应签发登录态: pair=%+v info=%+v", pair, info)
	}
	if info.Email != "newbie@example.com" {
		t.Fatalf("邮箱应归一化为小写: %q", info.Email)
	}
	var u model.User
	if err := h.db.Where("username = ?", "newbie").First(&u).Error; err != nil {
		t.Fatalf("用户未落库: %v", err)
	}
	if u.Nickname != "newbie" || u.Status != model.StatusEnabled || u.Password == testPassword {
		t.Fatalf("用户字段不符或口令未哈希: %+v", u)
	}
	var ur model.UserRole
	if err := h.db.Where("user_id = ? AND role_id = ?", u.ID, "r_user").First(&ur).Error; err != nil {
		t.Fatalf("应关联默认角色 r_user: %v", err)
	}
	// 注册后的令牌可直接通过会话校验，并可查询自己的资料。
	if ok, err := h.ValidateSession(ctx, sessionIDFromToken(t, h, pair.AccessToken), u.ID); err != nil || !ok {
		t.Fatalf("注册签发的会话应有效: ok=%v err=%v", ok, err)
	}
}

func TestSignupValidationAndUniqueness(t *testing.T) {
	h := newHarness(t, enableSignup)
	seedUserRole(t, h)
	ctx := context.Background()
	existing := newUser(t, h.db, "taken")
	existing.Email = "used@example.com"
	if err := h.db.Model(existing).Update("email", existing.Email).Error; err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		in   SignupInput
		code int
	}{
		{"用户名格式非法", SignupInput{Username: "1bad", Password: testPassword}, errs.CodeValidation},
		{"用户名过短", SignupInput{Username: "a", Password: testPassword}, errs.CodeValidation},
		{"口令强度不足", SignupInput{Username: "weak", Password: "abcdefgh"}, errs.CodeBadRequest},
		{"用户名重复", SignupInput{Username: "taken", Password: testPassword}, errs.CodeConflict},
		{"用户名大小写重复", SignupInput{Username: "TAKEN", Password: testPassword}, errs.CodeConflict},
		{"邮箱重复", SignupInput{Username: "other", Password: testPassword, Email: "USED@example.com"}, errs.CodeConflict},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := h.Signup(ctx, &c.in, meta())
			wantCode(t, err, c.code)
		})
	}
}

func TestSignupRequiresCaptchaWhenEnabled(t *testing.T) {
	h := newHarness(t, enableSignup, func(c *config.Config) { c.Security.CaptchaEnabled = true })
	seedUserRole(t, h)
	ctx := context.Background()

	_, _, err := h.Signup(ctx, &SignupInput{Username: "captcha1", Password: testPassword}, meta())
	wantCode(t, err, errs.CodeBadRequest)

	id, _, err := h.captcha.Generate()
	if err != nil {
		t.Fatalf("生成验证码失败: %v", err)
	}
	raw, err := h.cache.Get(ctx, "captcha:"+id)
	if err != nil {
		t.Fatalf("读验证码答案失败: %v", err)
	}
	_, _, err = h.Signup(ctx, &SignupInput{
		Username: "captcha1", Password: testPassword, CaptchaID: id, CaptchaCode: string(raw),
	}, meta())
	wantOK(t, err)
	if _, err := h.cache.Get(ctx, "captcha:"+id); err == nil {
		t.Fatal("注册成功后验证码应被消费")
	}
}

func TestSignupHandler(t *testing.T) {
	h := newHarness(t, enableSignup)
	seedUserRole(t, h)
	handler := NewHandler(h.Service, false, false)

	w, env := apitest.Call(t, handler.Signup, http.MethodPost, "/auth/signup",
		`{"username":"api-user","password":"`+testPassword+`"}`, nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var out struct {
		Token struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
		} `json:"token"`
		User struct {
			Username string `json:"username"`
		} `json:"user"`
	}
	apitest.Decode(t, env, &out)
	if out.Token.AccessToken == "" || out.User.Username != "api-user" {
		t.Fatalf("注册响应不完整: %+v", out)
	}
	if ck := cookieOf(w, "tenon_refresh"); ck == nil || !ck.HttpOnly || ck.Value != out.Token.RefreshToken {
		t.Fatalf("注册应写 HttpOnly 刷新 Cookie: %+v", ck)
	}

	// 重复注册返回 409。
	w, env = apitest.Call(t, handler.Signup, http.MethodPost, "/auth/signup",
		`{"username":"api-user","password":"`+testPassword+`"}`, nil)
	apitest.Expect(t, w, env, http.StatusConflict)
	if !strings.Contains(w.Body.String(), "用户名已存在") {
		t.Fatalf("冲突文案不符: %s", w.Body.String())
	}
}
