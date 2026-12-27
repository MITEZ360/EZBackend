package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
)

// newAPI 造接口层装置：服务层已接好临时库与进程内缓存，处理器按生产参数装配。
func newAPI(t *testing.T) (*Handler, *harness) {
	t.Helper()
	h := newHarness(t)
	return NewHandler(h.Service, false), h
}

func identityOf(u *model.User, sessionID string) *authn.Identity {
	return &authn.Identity{UserID: u.ID, Username: u.Username, SessionID: sessionID}
}

// cookieOf 从响应的 Set-Cookie 里取指定 cookie。
func cookieOf(w interface{ Result() *http.Response }, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestCaptchaHandler(t *testing.T) {
	h, hr := newAPI(t)
	hr.cfg.Security.CaptchaEnabled = true
	w, env := apitest.Call(t, h.Captcha, http.MethodGet, "/auth/captcha", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)

	var out struct {
		CaptchaID string `json:"captchaId"`
		Image     string `json:"image"`
		Enabled   bool   `json:"enabled"`
	}
	apitest.Decode(t, env, &out)
	if out.CaptchaID == "" || !strings.HasPrefix(out.Image, "data:image/png;base64,") {
		t.Fatalf("验证码内容不完整: %+v", out)
	}
	// 开关要如实下发：前端据此决定是否显示验证码输入框。
	if !out.Enabled {
		t.Fatal("装配时启用验证码，响应里的 enabled 应为 true")
	}
}

func TestLoginHandler(t *testing.T) {
	h, hr := newAPI(t)
	newUser(t, hr.db, "alice")

	// 缺字段：绑定即失败，不能进业务层。
	w, env := apitest.Call(t, h.Login, http.MethodPost, "/auth/login", `{"username":"alice"}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.Call(t, h.Login, http.MethodPost, "/auth/login",
		`{"username":"alice","password":"WrongPass1"}`, nil)
	apitest.Expect(t, w, env, http.StatusUnauthorized)

	w, env = apitest.Call(t, h.Login, http.MethodPost, "/auth/login",
		`{"username":"alice","password":"`+testPassword+`"}`, nil)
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
	if out.Token.AccessToken == "" || out.Token.RefreshToken == "" || out.User.Username != "alice" {
		t.Fatalf("登录响应不完整: %+v", out)
	}

	// 刷新令牌必须同时写 HttpOnly Cookie：XSS 拿不到它，也就偷不走长会话。
	ck := cookieOf(w, "tenon_refresh")
	if ck == nil {
		t.Fatal("登录成功后应下发刷新 Cookie")
	}
	if !ck.HttpOnly || ck.Value != out.Token.RefreshToken {
		t.Fatalf("Cookie 属性不符: %+v", ck)
	}
}

func TestRefreshHandler(t *testing.T) {
	h, hr := newAPI(t)
	newUser(t, hr.db, "bob")

	// 既没请求体也没 Cookie：直接 401，不能拿空令牌去查库。
	w, env := apitest.Call(t, h.Refresh, http.MethodPost, "/auth/refresh", `{}`, nil)
	apitest.Expect(t, w, env, http.StatusUnauthorized)

	pair, _, err := h.svc.Login(context.Background(),
		&LoginInput{Username: "bob", Password: testPassword}, meta())
	wantOK(t, err)

	// 走 Cookie 通路（前端通常不带 body）。
	w, env = apitest.CallWith(t, h.Refresh, nil, http.MethodPost, "/auth/refresh", "", nil,
		func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "tenon_refresh", Value: pair.RefreshToken})
		})
	apitest.Expect(t, w, env, http.StatusOK)
	var renewed TokenPair
	apitest.Decode(t, env, &renewed)
	if renewed.AccessToken == "" || renewed.RefreshToken == pair.RefreshToken {
		t.Fatalf("刷新应轮换令牌: %+v", renewed)
	}
	if ck := cookieOf(w, "tenon_refresh"); ck == nil || ck.Value != renewed.RefreshToken {
		t.Fatalf("刷新后应重写 Cookie: %+v", ck)
	}

	// 无效令牌：401 且把 Cookie 置空，否则浏览器会一直带着坏令牌重试。
	w, env = apitest.Call(t, h.Refresh, http.MethodPost, "/auth/refresh",
		`{"refreshToken":"no-such-token"}`, nil)
	apitest.Expect(t, w, env, http.StatusUnauthorized)
	if ck := cookieOf(w, "tenon_refresh"); ck == nil || ck.Value != "" {
		t.Fatalf("失败响应应清空刷新 Cookie: %+v", ck)
	}
}

func TestLogoutHandler(t *testing.T) {
	h, hr := newAPI(t)
	u := newUser(t, hr.db, "carol")

	// 未登录也能调（幂等退出）：清 Cookie 并回成功，避免前端卡在登录页。
	w, env := apitest.Call(t, h.Logout, http.MethodPost, "/auth/logout", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	if ck := cookieOf(w, "tenon_refresh"); ck == nil || ck.Value != "" {
		t.Fatalf("退出应清空刷新 Cookie: %+v", ck)
	}

	pair, _, err := h.svc.Login(context.Background(),
		&LoginInput{Username: "carol", Password: testPassword}, meta())
	wantOK(t, err)
	sid := sessionIDFromToken(t, hr, pair.AccessToken)

	w, env = apitest.CallAs(t, h.Logout, identityOf(u, sid), http.MethodPost, "/auth/logout", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	if ok, _ := h.svc.ValidateSession(context.Background(), sid, u.ID); ok {
		t.Fatal("退出后当前会话应失效")
	}
}

func TestProfileHandler(t *testing.T) {
	h, hr := newAPI(t)
	u := newUser(t, hr.db, "dave")
	hr.menus.perms = []string{"dashboard:view"}
	hr.menus.menus = []*model.Menu{{Name: "首页", Perm: "dashboard:view"}}

	// 没注入主体即「未登录」，必须 401 而不是空对象 200。
	w, env := apitest.Call(t, h.Profile, http.MethodGet, "/auth/profile", "", nil)
	apitest.Expect(t, w, env, http.StatusUnauthorized)

	w, env = apitest.CallAs(t, h.Profile, identityOf(u, "sess-1"), http.MethodGet, "/auth/profile", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var p Profile
	apitest.Decode(t, env, &p)
	if p.User == nil || p.User.Username != "dave" || p.User.SessionID != "sess-1" {
		t.Fatalf("资料不符: %+v", p.User)
	}
	if len(p.Menus) != 1 || p.Menus[0].Name != "首页" {
		t.Fatalf("菜单未透传: %+v", p.Menus)
	}
}

func TestUpdateProfileHandler(t *testing.T) {
	h, hr := newAPI(t)
	u := newUser(t, hr.db, "erin")
	id := identityOf(u, "s")

	w, env := apitest.CallAs(t, h.UpdateProfile, id, http.MethodPut, "/auth/profile", `{}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.CallAs(t, h.UpdateProfile, id, http.MethodPut, "/auth/profile",
		`{"nickname":"小艾","email":"erin@example.com"}`, nil)
	apitest.Expect(t, w, env, http.StatusOK)

	var got model.User
	if err := hr.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if got.Nickname != "小艾" || got.Email != "erin@example.com" {
		t.Fatalf("资料未落库: %+v", got)
	}
}

func TestUpdatePreferencesHandler(t *testing.T) {
	h, hr := newAPI(t)
	u := newUser(t, hr.db, "frank")
	id := identityOf(u, "s")

	w, env := apitest.CallAs(t, h.UpdatePreferences, id, http.MethodPut, "/auth/preferences", `{`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.CallAs(t, h.UpdatePreferences, id, http.MethodPut, "/auth/preferences",
		`{"timezone":"Mars/Olympus"}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.CallAs(t, h.UpdatePreferences, id, http.MethodPut, "/auth/preferences",
		`{"locale":"en","theme":""}`, nil)
	apitest.Expect(t, w, env, http.StatusOK)
}

func TestChangePasswordHandler(t *testing.T) {
	h, hr := newAPI(t)
	u := newUser(t, hr.db, "grace")

	w, env := apitest.Call(t, h.ChangePassword, http.MethodPut, "/auth/password",
		`{"oldPassword":"`+testPassword+`","newPassword":"NewPassw0rd"}`, nil)
	apitest.Expect(t, w, env, http.StatusUnauthorized)

	// 弱口令：低于 8 位在绑定层就被拦下。
	w, env = apitest.CallAs(t, h.ChangePassword, identityOf(u, "s"), http.MethodPut, "/auth/password",
		`{"oldPassword":"`+testPassword+`","newPassword":"short"}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.CallAs(t, h.ChangePassword, identityOf(u, "s"), http.MethodPut, "/auth/password",
		`{"oldPassword":"`+testPassword+`","newPassword":"NewPassw0rd"}`, nil)
	apitest.Expect(t, w, env, http.StatusOK)

	var got model.User
	if err := hr.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if !authn.CheckPassword(got.Password, "NewPassw0rd") {
		t.Fatal("口令未更新")
	}
}

func TestTOTPHandlers(t *testing.T) {
	h, hr := newAPI(t)
	u := newUser(t, hr.db, "heidi")
	id := identityOf(u, "s")

	w, env := apitest.CallAs(t, h.SetupTOTP, id, http.MethodPost, "/auth/totp/setup", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var setup TOTPSetupOutput
	apitest.Decode(t, env, &setup)
	if setup.Secret == "" {
		t.Fatal("应返回密钥")
	}

	// 缺 code：绑定层拦下，不能拿空串去校验（空串校验必过就成后门）。
	w, env = apitest.CallAs(t, h.EnableTOTP, id, http.MethodPost, "/auth/totp/enable", `{}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.CallAs(t, h.EnableTOTP, id, http.MethodPost, "/auth/totp/enable",
		`{"code":"000000"}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.CallAs(t, h.RegenerateRecoveryCodes, id, http.MethodPost,
		"/auth/totp/recovery-codes", `{"code":"000000"}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)

	w, env = apitest.CallAs(t, h.DisableTOTP, id, http.MethodPost, "/auth/totp/disable",
		`{"code":""}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)
}

func TestSessionsHandlers(t *testing.T) {
	h, hr := newAPI(t)
	u := newUser(t, hr.db, "ivan")

	pair, _, err := h.svc.Login(context.Background(),
		&LoginInput{Username: "ivan", Password: testPassword}, meta())
	wantOK(t, err)
	sid := sessionIDFromToken(t, hr, pair.AccessToken)

	w, env := apitest.CallAs(t, h.Sessions, identityOf(u, sid), http.MethodGet, "/auth/sessions", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var list []*SessionInfo
	apitest.Decode(t, env, &list)
	if len(list) != 1 || !list[0].Current || list[0].ID != sid {
		t.Fatalf("在线会话不符: %+v", list)
	}

	// 踢不存在的设备：404，而不是静默成功。
	w, env = apitest.CallAs(t, h.RevokeSession, identityOf(u, sid), http.MethodDelete,
		"/auth/sessions/no-such", "", apitest.Path("no-such"))
	apitest.Expect(t, w, env, http.StatusNotFound)

	w, env = apitest.CallAs(t, h.RevokeSession, identityOf(u, sid), http.MethodDelete,
		"/auth/sessions/"+sid, "", apitest.Path(sid))
	apitest.Expect(t, w, env, http.StatusOK)
	if ok, _ := h.svc.ValidateSession(context.Background(), sid, u.ID); ok {
		t.Fatal("注销后会话应失效")
	}
}

func TestPublicConfigHandler(t *testing.T) {
	h, hr := newAPI(t)
	hr.cfg.App.Version = "v9.9.9"
	hr.cfg.App.Icon = "https://cdn.example.com/icon.png"
	hr.cfg.Security.CaptchaEnabled = true
	hr.cfg.CN.RegisterEnabled = true

	w, env := apitest.Call(t, h.PublicConfig, http.MethodGet, "/public/config", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var out map[string]any
	apitest.Decode(t, env, &out)
	if out["version"] != "v9.9.9" || out["icon"] != "https://cdn.example.com/icon.png" ||
		out["captchaEnabled"] != true || out["registerEnabled"] != true {
		t.Fatalf("公开配置不符: %+v", out)
	}
	if out["siteName"] != "Tenon" {
		t.Fatalf("未配置 site.name 应回落 app.name，实际 %v", out["siteName"])
	}
	// 参数配置的站点名称优先于 app.name。
	h.svc.SetSysConfig(stubSysConfig{"site.name": " Keel 平台 "})
	w, env = apitest.Call(t, h.PublicConfig, http.MethodGet, "/public/config", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	apitest.Decode(t, env, &out)
	if out["siteName"] != "Keel 平台" {
		t.Fatalf("公开配置应下发 site.name，实际 %v", out["siteName"])
	}
	h.svc.SetSysConfig(nil)
}

func TestValidateSessionHandlerDelegates(t *testing.T) {
	h, hr := newAPI(t)
	u := newUser(t, hr.db, "judy")

	pair, _, err := h.svc.Login(context.Background(),
		&LoginInput{Username: "judy", Password: testPassword}, meta())
	wantOK(t, err)
	sid := sessionIDFromToken(t, hr, pair.AccessToken)

	ok, err := h.ValidateSession(context.Background(), sid, u.ID)
	wantOK(t, err)
	if !ok {
		t.Fatal("中间件取用的校验入口应返回有效")
	}
	if ok, _ := h.ValidateSession(context.Background(), sid, "other"); ok {
		t.Fatal("用户不匹配应判无效")
	}
}
