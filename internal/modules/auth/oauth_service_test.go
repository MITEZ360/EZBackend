package auth

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/testkit"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/httpc"
)

// ---------------------------------------------------------------- OAuth 装置

// newOAuthHarness 造一个带渠道配置的认证服务，并把外部依赖换成替身：
// 缓存用可注入故障的 testkit.Cache，HTTP 用可编排响应的 testkit.HTTP。
// 不连任何第三方、不联网。
func newOAuthHarness(t *testing.T, providers ...config.OAuthProvider) (*harness, *testkit.HTTP, *testkit.Cache) {
	t.Helper()
	h := newHarness(t, func(c *config.Config) {
		c.OAuth.Enabled = true
		c.OAuth.StateTTL = 5 * time.Minute
		c.OAuth.Providers = providers
	})
	mock := testkit.NewHTTP()
	tc := testkit.NewCache()
	h.Service.cache = tc
	h.oauth.client = httpc.NewWithClient("oauth.test", mock.Client())
	return h, mock, tc
}

func stdProvider() config.OAuthProvider {
	return config.OAuthProvider{
		Name: "github", Label: "GitHub", Icon: "github", Enabled: true,
		ClientID: "cid", ClientSecret: "secret",
		AuthURL: "https://provider.test/authorize", TokenURL: "https://provider.test/token",
		UserInfoURL: "https://provider.test/user", Scopes: []string{"read:user"},
		AutoRegister: true, DefaultRoles: []string{"member"},
	}
}

// oauthCtx 把替身 HTTP 客户端塞进 ctx：
// oauth2 库从 context 里取客户端，这样标准协议的令牌交换也不会真联网。
func oauthCtx(mock *testkit.HTTP) context.Context {
	return context.WithValue(context.Background(), oauth2.HTTPClient, mock.Client())
}

// startOAuth 走一次 Authorize 拿到 state，返回 state 与授权地址。
func startOAuth(t *testing.T, h *harness, name, mode, userID string) (string, string) {
	t.Helper()
	url, state, err := h.oauth.Authorize(context.Background(), name, mode, userID,
		"https://app.test/callback")
	wantOK(t, err)
	return url, state
}

// ---------------------------------------------------------------- 渠道视图

func TestOAuthProvidersView(t *testing.T) {
	gh := stdProvider()
	gh.Label = "" // 未配置展示名时按渠道名首字母大写兜底
	gh.Icon = "gh"
	broken := stdProvider()
	broken.Name = "broken"
	broken.Enabled = true
	broken.ClientID = "" // 配置不完整，应被跳过
	h, _, _ := newOAuthHarness(t, gh, broken)

	// 配置不完整的渠道不能出现在登录页：前端点了只会 404。
	if !h.oauth.Enabled() {
		t.Fatal("有可用渠道时 Enabled 应为 true")
	}
	list := h.oauth.Providers()
	if len(list) != 1 {
		t.Fatalf("只应暴露可用渠道，实际 %+v", list)
	}
	if list[0].Name != "github" || list[0].Label != "Github" || list[0].Icon != "gh" {
		t.Fatalf("渠道视图不符: %+v", list[0])
	}

	// 渠道名按大小写不敏感查找，前端传 GITHUB 也能用。
	if _, err := h.oauth.provider("GITHUB"); err != nil {
		t.Fatalf("渠道名应大小写不敏感: %v", err)
	}
	_, err := h.oauth.provider("gitlab")
	wantCode(t, err, errs.CodeNotFound)

	// 完全没开时 Enabled 为 false，登录页据此隐藏第三方入口。
	off := newHarness(t) // 默认 OAuth.Enabled=false
	if off.oauth.Enabled() || len(off.oauth.Providers()) != 0 {
		t.Fatal("未启用时不应有任何渠道")
	}
}

func TestOAuthAuthorize(t *testing.T) {
	p := stdProvider()
	p.ExtraAuth = map[string]string{"prompt": "consent"}
	h, _, tc := newOAuthHarness(t, p)

	_, _, err := h.oauth.Authorize(context.Background(), "gitlab", "login", "", "https://app.test/cb")
	wantCode(t, err, errs.CodeNotFound)

	url, state := startOAuth(t, h, "github", "login", "")
	if !strings.Contains(url, "client_id=cid") || !strings.Contains(url, "response_type=code") {
		t.Fatalf("授权地址缺少必要参数: %s", url)
	}
	if !strings.Contains(url, "state="+state) || !strings.Contains(url, "redirect_uri=") {
		t.Fatalf("授权地址缺少 state 或回跳地址: %s", url)
	}
	if !strings.Contains(url, "prompt=consent") {
		t.Fatalf("extra_auth 未附加: %s", url)
	}

	// state 必须落缓存：回调时用它确认「这次授权是我们发起的」。
	raw, err := tc.Get(context.Background(), oauthStatePrefix+state)
	if err != nil || len(raw) == 0 {
		t.Fatalf("state 未落缓存: %v", err)
	}
	// 每次发起都要新的 state，不能复用。
	_, state2 := startOAuth(t, h, "github", "login", "")
	if state2 == state {
		t.Fatal("state 必须一次一发，不能复用")
	}

	// 缓存写不进去时不能假装成功：否则回调必然验不过 state。
	tc.Block("set")
	_, _, err = h.oauth.Authorize(context.Background(), "github", "login", "", "https://app.test/cb")
	wantCode(t, err, errs.CodeInternal)
}

func TestOAuthAuthorizeSuffix(t *testing.T) {
	p := stdProvider()
	p.Name = "wechat"
	p.Protocol = "wechat"
	p.AuthorizeSuffix = "#wechat_redirect"
	h, _, _ := newOAuthHarness(t, p)

	url, _ := startOAuth(t, h, "wechat", "login", "")
	if !strings.HasSuffix(url, "#wechat_redirect") {
		t.Fatalf("微信授权地址必须带 #wechat_redirect: %s", url)
	}
}

// ---------------------------------------------------------------- 回调：state 校验

func TestOAuthCallbackStateChecks(t *testing.T) {
	gitlab := stdProvider()
	gitlab.Name = "gitlab"
	h, mock, tc := newOAuthHarness(t, stdProvider(), gitlab)
	ctx := oauthCtx(mock)

	// 没有 state：可能是伪造的回调，直接拒绝。
	_, err := h.oauth.Callback(ctx, "github", "code", "no-such-state", "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)

	// state 存在但渠道对不上：换渠道重放。
	_, state := startOAuth(t, h, "github", "login", "")
	_, err = h.oauth.Callback(ctx, "gitlab", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)

	// 超时：超过 StateTTL 的授权不能再用。
	expired := `{"provider":"github","mode":"login","createdAt":1}`
	_ = tc.Set(context.Background(), oauthStatePrefix+"old-state", []byte(expired), time.Minute)
	_, err = h.oauth.Callback(ctx, "github", "code", "old-state", "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)

	// state 一次性：用掉的再提交要失效（防重放）。
	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"u-1","preferred_username":"one"}`)
	_, state = startOAuth(t, h, "github", "login", "")
	_, err = h.oauth.Callback(ctx, "github", "code", state, "https://app.test/cb", meta())
	wantOK(t, err)
	_, err = h.oauth.Callback(ctx, "github", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)
}

// ---------------------------------------------------------------- 回调：登录与注册

func TestOAuthCallbackAutoRegister(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())
	role := &model.Role{Code: "member", Name: "成员", Status: model.StatusEnabled}
	mustCreate(t, h.db, role)

	mock.On("POST", "/token", 200, `{"access_token":"tk-1","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-1","preferred_username":"octocat",
		"name":"Octo Cat","email":"octo@example.com","email_verified":true,
		"picture":"https://cdn.test/a.png"}`)

	ctx := oauthCtx(mock)
	_, state := startOAuth(t, h, "github", "login", "")
	res, err := h.oauth.Callback(ctx, "github", "code", state, "https://app.test/cb", meta())
	wantOK(t, err)

	if res.Mode != "login" || res.Token == nil || res.Token.AccessToken == "" {
		t.Fatalf("回调结果不符: %+v", res)
	}
	if res.User == nil || res.User.Username != "octocat" || res.User.Email != "octo@example.com" {
		t.Fatalf("用户信息不符: %+v", res.User)
	}

	// 自动注册的账号：默认角色要挂上，绑定关系要落库。
	var user model.User
	if err := h.db.First(&user, "id = ?", res.User.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	if user.Status != model.StatusEnabled || user.Remark == "" {
		t.Fatalf("自动注册用户字段不符: %+v", user)
	}
	// 外部账号拿不到密码，落库的应是随机串而不是空串（空串会让口令校验直接过）。
	if user.Password == "" {
		t.Fatal("自动注册用户必须有口令哈希占位")
	}
	var ur model.UserRole
	if err := h.db.First(&ur, "user_id = ?", user.ID).Error; err != nil || ur.RoleID != role.ID {
		t.Fatalf("默认角色未分配: %v %+v", err, ur)
	}
	var binding model.UserOAuthBinding
	if err := h.db.First(&binding, "user_id = ?", user.ID).Error; err != nil {
		t.Fatalf("绑定关系未落库: %v", err)
	}
	if binding.Provider != "github" || binding.Subject != "ext-1" {
		t.Fatalf("绑定内容不符: %+v", binding)
	}

	// 授权令牌必须按配置发给第三方，否则拿不到用户信息。
	reqs := mock.Requests()
	if len(reqs) < 2 || !strings.Contains(reqs[1].Header.Get("Authorization"), "tk-1") {
		t.Fatalf("用户信息请求未带令牌: %+v", reqs)
	}

	// 第二次登录走已有绑定，不能再建一个用户。
	_, state2 := startOAuth(t, h, "github", "login", "")
	res2, err := h.oauth.Callback(ctx, "github", "code", state2, "https://app.test/cb", meta())
	wantOK(t, err)
	if res2.User.ID != res.User.ID {
		t.Fatalf("同一外部账号应回到同一用户: %s vs %s", res2.User.ID, res.User.ID)
	}
	var n int64
	if err := h.db.Model(&model.User{}).Where("username = ?", "octocat").Count(&n).Error; err != nil {
		t.Fatalf("统计用户失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("不应重复注册，实际 %d 个同名用户", n)
	}
}

func TestOAuthRegisterUsernameConflict(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())
	newUser(t, h.db, "octocat") // 已存在同名本地账号

	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-2","preferred_username":"octocat","email":"o@x.com"}`)

	_, state := startOAuth(t, h, "github", "login", "")
	res, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantOK(t, err)
	if res.User.Username != "octocat_2" {
		t.Fatalf("同名时应加序号，实际 %s", res.User.Username)
	}
}

func TestOAuthAutoRegisterDisabled(t *testing.T) {
	p := stdProvider()
	p.AutoRegister = false
	h, mock, _ := newOAuthHarness(t, p)

	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-9","preferred_username":"nobody"}`)

	_, state := startOAuth(t, h, "github", "login", "")
	_, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeForbidden)
}

func TestOAuthLinkExisting(t *testing.T) {
	p := stdProvider()
	p.LinkExisting = true
	h, mock, _ := newOAuthHarness(t, p)
	local := newUser(t, h.db, "linked")
	if err := h.db.Model(&model.User{}).Where("id = ?", local.ID).
		Update("email", "linked@example.com").Error; err != nil {
		t.Fatalf("设置邮箱失败: %v", err)
	}

	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-link","preferred_username":"someone",
		"email":"linked@example.com","email_verified":true}`)

	_, state := startOAuth(t, h, "github", "login", "")
	res, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantOK(t, err)
	if res.User.ID != local.ID {
		t.Fatalf("已验证邮箱应关联到已有账号，实际新建了 %s", res.User.ID)
	}

	// 邮箱未验证时不能关联：否则可以用任意邮箱抢占本地账号。
	p2 := stdProvider()
	p2.Name = "gitlab"
	p2.LinkExisting = true
	p2.AutoRegister = false
	h2, mock2, _ := newOAuthHarness(t, p2)
	newUser(t, h2.db, "victim")
	if err := h2.db.Model(&model.User{}).Where("username = ?", "victim").
		Update("email", "victim@example.com").Error; err != nil {
		t.Fatalf("设置邮箱失败: %v", err)
	}
	mock2.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock2.On("GET", "/user", 200, `{"sub":"ext-evil","preferred_username":"evil",
		"email":"victim@example.com","email_verified":false}`)

	_, state2 := startOAuth(t, h2, "gitlab", "login", "")
	_, err = h2.oauth.Callback(oauthCtx(mock2), "gitlab", "code", state2, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeForbidden)
}

func TestOAuthLinkByUsername(t *testing.T) {
	p := stdProvider()
	p.LinkExisting = true
	p.MatchBy = "username"
	p.AutoRegister = false
	h, mock, _ := newOAuthHarness(t, p)
	local := newUser(t, h.db, "byName")

	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	// 关联分支的入口条件是「有邮箱且已验证」，即使按用户名匹配也一样：
	// 邮箱缺失时直接跳过关联，这里的字段不能省。
	mock.On("GET", "/user", 200, `{"sub":"ext-name","preferred_username":"byName",
		"email":"byname@example.com","email_verified":true}`)

	_, state := startOAuth(t, h, "github", "login", "")
	res, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantOK(t, err)
	if res.User.ID != local.ID {
		t.Fatalf("按用户名应关联到已有账号")
	}
}

func TestOAuthCallbackRejectsDisabledUser(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())
	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-off","preferred_username":"off"}`)

	ctx := oauthCtx(mock)
	_, state := startOAuth(t, h, "github", "login", "")
	res, err := h.oauth.Callback(ctx, "github", "code", state, "https://app.test/cb", meta())
	wantOK(t, err)

	if err := h.db.Model(&model.User{}).Where("id = ?", res.User.ID).
		Update("status", model.StatusDisabled).Error; err != nil {
		t.Fatalf("禁用用户失败: %v", err)
	}
	_, state2 := startOAuth(t, h, "github", "login", "")
	_, err = h.oauth.Callback(ctx, "github", "code", state2, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeForbidden)
}

// ---------------------------------------------------------------- 回调：绑定模式

func TestOAuthBindMode(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())
	local := newUser(t, h.db, "binder")

	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-bind","preferred_username":"binder_ext"}`)

	ctx := oauthCtx(mock)
	_, state := startOAuth(t, h, "github", "bind", local.ID)
	res, err := h.oauth.Callback(ctx, "github", "code", state, "https://app.test/cb", meta())
	wantOK(t, err)

	// 绑定模式不签发会话：前端此时已经在登录态，再发一套令牌等于换账号。
	if res.Mode != "bind" || res.Token != nil {
		t.Fatalf("绑定模式不应签发令牌: %+v", res)
	}
	var binding model.UserOAuthBinding
	if err := h.db.First(&binding, "user_id = ?", local.ID).Error; err != nil {
		t.Fatalf("绑定未落库: %v", err)
	}
	if binding.Subject != "ext-bind" {
		t.Fatalf("绑定内容不符: %+v", binding)
	}

	// 同一外部账号再绑一次是幂等成功（用户可能重复点授权）。
	_, state2 := startOAuth(t, h, "github", "bind", local.ID)
	wantOK(t, func() error {
		_, e := h.oauth.Callback(ctx, "github", "code", state2, "https://app.test/cb", meta())
		return e
	}())

	// 换一个外部账号绑到同一个本地账号：同一渠道只允许一条绑定，必须拒绝。
	h2, mock2, _ := newOAuthHarness(t, stdProvider())
	holder := newUser(t, h2.db, "bind-holder")
	mustCreate(t, h2.db, &model.UserOAuthBinding{
		UserID: holder.ID, Provider: "github", Subject: "ext-other-1",
	})
	mock2.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock2.On("GET", "/user", 200, `{"sub":"ext-other","preferred_username":"other_ext"}`)
	_, state5 := startOAuth(t, h2, "github", "bind", holder.ID)
	_, err = h2.oauth.Callback(oauthCtx(mock2), "github", "code", state5, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeConflict)

}

// 绑定模式的两种异常输入要在「还没有任何绑定」的干净装置里验：
// 一旦外部账号已绑定过，任何后续回调都会先命中「已绑在别人身上」的分支。
func TestOAuthBindSessionErrors(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())
	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-x","preferred_username":"x"}`)
	ctx := oauthCtx(mock)

	// 绑定会话丢了 userId：没法知道要绑给谁，必须拒绝而不是随便找个人绑上。
	_, state := startOAuth(t, h, "github", "bind", "")
	_, err := h.oauth.Callback(ctx, "github", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeUnauthorized)

	// 待绑定的本地账号已被删。
	_, state2 := startOAuth(t, h, "github", "bind", "ghost")
	_, err = h.oauth.Callback(ctx, "github", "code", state2, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeNotFound)
}

func TestOAuthBindConflictOnForeignBinding(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())
	owner := newUser(t, h.db, "owner")
	other := newUser(t, h.db, "other")
	mustCreate(t, h.db, &model.UserOAuthBinding{
		UserID: owner.ID, Provider: "github", Subject: "ext-shared",
	})

	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-shared","preferred_username":"shared"}`)

	// 外部账号已绑在别人身上：绑定流程必须明确拒绝，
	// 否则前端会提示「绑定成功」而实际关系没建立。
	_, state := startOAuth(t, h, "github", "bind", other.ID)
	_, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeConflict)

	// 登录模式则正常落到绑定所属账号。
	_, state2 := startOAuth(t, h, "github", "login", "")
	res, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state2, "https://app.test/cb", meta())
	wantOK(t, err)
	if res.User.ID != owner.ID {
		t.Fatalf("应登录到绑定所属账号，实际 %s", res.User.ID)
	}
}

func TestOAuthBindingOwnerMissing(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())
	mustCreate(t, h.db, &model.UserOAuthBinding{UserID: "ghost", Provider: "github", Subject: "ext-ghost"})

	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 200, `{"sub":"ext-ghost","preferred_username":"ghost"}`)

	// 绑定指向的本地账号已被删：不能凭空建号，也不能当登录成功。
	_, state := startOAuth(t, h, "github", "login", "")
	_, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeUnauthorized)
}

// ---------------------------------------------------------------- 令牌交换与用户信息（厂商协议）

func TestOAuthExchangeErrors(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())

	// 令牌接口 500：不能把第三方错误原文透给前端。
	mock.On("POST", "/token", 500, `internal error`)
	_, state := startOAuth(t, h, "github", "login", "")
	_, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)

	// 网络错误（连不上）。
	down := testkit.NewHTTP()
	down.OnFunc("POST", "/token", func(*http.Request) (*http.Response, error) {
		return nil, testkit.ErrUnavailable
	})
	_, state = startOAuth(t, h, "github", "login", "")
	_, err = h.oauth.Callback(oauthCtx(down), "github", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)
}

func TestOAuthWechatProtocol(t *testing.T) {
	p := stdProvider()
	p.Name = "wechat"
	p.Protocol = "wechat"
	p.AuthorizeSuffix = "#wechat_redirect"
	p.TokenURL = "https://api.weixin.test/sns/oauth2/access_token"
	p.UserInfoURL = "https://api.weixin.test/sns/userinfo?access_token={token}&openid={openid}"
	p.FieldMap = map[string]string{"id": "openid"}
	p.TokenParamsInQuery = true
	p.AutoRegister = true
	h, mock, _ := newOAuthHarness(t, p)

	// 微信把业务错误放在 HTTP 200 的响应体里，必须解析 errcode。
	mock.On("GET", "/sns/oauth2/access_token", 200, `{"errcode":40013,"errmsg":"invalid appid"}`)
	_, state := startOAuth(t, h, "wechat", "login", "")
	_, err := h.oauth.Callback(oauthCtx(mock), "wechat", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)
	e := errs.From(err)
	if !strings.Contains(e.Message, "invalid appid") || !strings.Contains(e.Message, "40013") {
		t.Fatalf("错误信息应带厂商 errcode：%s", e.Message)
	}

	// 正常：令牌阶段拿到 openid，再拼进用户信息地址。
	h2, mock2, _ := newOAuthHarness(t, p)
	mock2.On("GET", "/sns/oauth2/access_token", 200,
		`{"access_token":"wtk","openid":"oid-1","unionid":"uid-1"}`)
	mock2.On("GET", "/sns/userinfo", 200, `{"openid":"oid-1","nickname":"微信用户","headimgurl":"https://cdn.test/w.png"}`)

	ctx := oauthCtx(mock2)
	url, state2, err := h2.oauth.Authorize(ctx, "wechat", "login", "", "https://app.test/cb")
	wantOK(t, err)
	if !strings.HasSuffix(url, "#wechat_redirect") {
		t.Fatalf("微信授权地址缺少后缀: %s", url)
	}
	res, err := h2.oauth.Callback(ctx, "wechat", "code", state2, "https://app.test/cb", meta())
	wantOK(t, err)
	if res.User.Nickname != "微信用户" || res.User.Avatar == "" {
		t.Fatalf("微信资料未映射: %+v", res.User)
	}
	// 令牌请求参数走 query，且带 appid/secret（微信要求）。
	reqs := mock2.Requests()
	if len(reqs) == 0 || !strings.Contains(reqs[0].URL, "appid=cid") {
		t.Fatalf("微信令牌请求参数不符: %+v", reqs)
	}

	// 响应里没有 access_token：明确报错，不能拿空令牌往下走。
	h3, mock3, _ := newOAuthHarness(t, p)
	mock3.On("GET", "/sns/oauth2/access_token", 200, `{"openid":"oid-1"}`)
	_, state3 := startOAuth(t, h3, "wechat", "login", "")
	_, err = h3.oauth.Callback(oauthCtx(mock3), "wechat", "code", state3, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)
}

func TestOAuthQQProtocol(t *testing.T) {
	p := stdProvider()
	p.Name = "qq"
	p.Protocol = "qq"
	p.TokenURL = "https://graph.qq.test/oauth2.0/token"
	p.UserInfoURL = "https://graph.qq.test/user/get_user_info?access_token={token}&openid={openid}"
	p.ProfilePrefetchURL = "https://graph.qq.test/oauth2.0/me?access_token={token}"
	p.ProfilePrefetchFields = map[string]string{"openid": "openid"}
	p.ProfileJSONP = true
	p.FieldMap = map[string]string{"id": "openid"}
	p.AutoRegister = true
	h, mock, _ := newOAuthHarness(t, p)

	// QQ 的令牌接口默认返回查询串而不是 JSON。
	mock.On("POST", "/oauth2.0/token", 200, `access_token=qtk&expires_in=7776000&openid=oid-qq`)
	// /oauth2.0/me 是 JSONP 形式的响应。
	mock.On("GET", "/oauth2.0/me", 200, "callback( {\"client_id\":\"cid\",\"openid\":\"oid-qq\"} );")
	mock.On("GET", "/user/get_user_info", 200, `{"ret":0,"nickname":"企鹅","figureurl_qq":"https://cdn.test/q.png"}`)

	res, err := func() (*OAuthCallbackResult, error) {
		_, state := startOAuth(t, h, "qq", "login", "")
		return h.oauth.Callback(oauthCtx(mock), "qq", "code", state, "https://app.test/cb", meta())
	}()
	wantOK(t, err)
	if res.User.Nickname != "企鹅" {
		t.Fatalf("QQ 资料未映射: %+v", res.User)
	}
	var binding model.UserOAuthBinding
	if err := h.db.First(&binding, "user_id = ?", res.User.ID).Error; err != nil {
		t.Fatalf("QQ 绑定未落库: %v", err)
	}
	if binding.Subject != "oid-qq" {
		t.Fatalf("应从 JSONP 的 openid 取到唯一标识，实际 %q", binding.Subject)
	}

	// QQ 业务错误用 ret 表示。
	h2, mock2, _ := newOAuthHarness(t, p)
	mock2.On("POST", "/oauth2.0/token", 200, `access_token=qtk&openid=oid-qq`)
	mock2.On("GET", "/oauth2.0/me", 200, "callback({\"openid\":\"oid-qq\"});")
	mock2.On("GET", "/user/get_user_info", 200, `{"ret":100013,"msg":"参数错误"}`)
	_, state2, err := h2.oauth.Authorize(context.Background(), "qq", "login", "", "https://app.test/cb")
	wantOK(t, err)
	_, err = h2.oauth.Callback(oauthCtx(mock2), "qq", "code", state2, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)
}

// ---------------------------------------------------------------- 用户信息异常

func TestOAuthProfileErrors(t *testing.T) {
	h, mock, _ := newOAuthHarness(t, stdProvider())

	// 用户信息接口 500。
	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock.On("GET", "/user", 500, `boom`)
	_, state := startOAuth(t, h, "github", "login", "")
	_, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)

	// 不是合法 JSON。
	h2, mock2, _ := newOAuthHarness(t, stdProvider())
	mock2.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock2.On("GET", "/user", 200, `not-json`)
	_, state2 := startOAuth(t, h2, "github", "login", "")
	_, err = h2.oauth.Callback(oauthCtx(mock2), "github", "code", state2, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)

	// 缺少唯一标识：没有 subject 就无法建立绑定，必须明确报错，
	// 否则会用一个空标识的绑定把不同的人当成同一个人。
	h3, mock3, _ := newOAuthHarness(t, stdProvider())
	mock3.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock3.On("GET", "/user", 200, `{"preferred_username":"no-id"}`)
	_, state3 := startOAuth(t, h3, "github", "login", "")
	_, err = h3.oauth.Callback(oauthCtx(mock3), "github", "code", state3, "https://app.test/cb", meta())
	wantCode(t, err, errs.CodeBadRequest)
}

func TestOAuthFetchEmailFallback(t *testing.T) {
	p := stdProvider()
	p.EmailURL = "https://api.github.test/user/emails"
	h, mock, _ := newOAuthHarness(t, p)

	mock.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	// 用户信息里没有邮箱，需要再打一次邮箱接口。
	mock.On("GET", "/user", 200, `{"sub":"ext-mail","preferred_username":"mailer"}`)
	mock.On("GET", "/user/emails", 200,
		`[{"email":"old@x.com","verified":true},{"email":"primary@x.com","primary":true,"verified":true}]`)

	_, state := startOAuth(t, h, "github", "login", "")
	res, err := h.oauth.Callback(oauthCtx(mock), "github", "code", state, "https://app.test/cb", meta())
	wantOK(t, err)
	if res.User.Email != "primary@x.com" {
		t.Fatalf("应优先取 primary+verified 的邮箱，实际 %q", res.User.Email)
	}

	// 邮箱接口挂了不影响登录（邮箱不是必填）。
	h2, mock2, _ := newOAuthHarness(t, p)
	mock2.On("POST", "/token", 200, `{"access_token":"tk","token_type":"bearer"}`)
	mock2.On("GET", "/user", 200, `{"sub":"ext-mail2","preferred_username":"mailer2"}`)
	mock2.On("GET", "/user/emails", 502, `bad gateway`)
	_, state2 := startOAuth(t, h2, "github", "login", "")
	res2, err := h2.oauth.Callback(oauthCtx(mock2), "github", "code", state2, "https://app.test/cb", meta())
	wantOK(t, err)
	if res2.User.Email != "" {
		t.Fatalf("取不到邮箱时应留空，实际 %q", res2.User.Email)
	}
}

// ---------------------------------------------------------------- 绑定列表与解绑

func TestOAuthBindingsAndUnbind(t *testing.T) {
	h, _, _ := newOAuthHarness(t, stdProvider())
	u := newUser(t, h.db, "bind-owner")
	mustCreate(t, h.db, &model.UserOAuthBinding{UserID: u.ID, Provider: "github", Subject: "s1"})
	mustCreate(t, h.db, &model.UserOAuthBinding{UserID: u.ID, Provider: "qq", Subject: "s2"})

	list, err := h.oauth.Bindings(context.Background(), u.ID)
	wantOK(t, err)
	if len(list) != 2 {
		t.Fatalf("绑定列表应为 2 条，实际 %d", len(list))
	}

	wantCode(t, h.oauth.Unbind(context.Background(), u.ID, "wechat"), errs.CodeNotFound)
	wantOK(t, h.oauth.Unbind(context.Background(), u.ID, "GITHUB"))

	// 解绑必须是物理删除：软删除的行仍会占用 (provider, subject) 唯一键，
	// 会导致「解绑后重新绑定」失败。
	var n int64
	if err := h.db.Unscoped().Model(&model.UserOAuthBinding{}).
		Where("user_id = ? AND provider = ?", u.ID, "github").Count(&n).Error; err != nil {
		t.Fatalf("统计绑定失败: %v", err)
	}
	if n != 0 {
		t.Fatalf("解绑应物理删除，仍剩 %d 行", n)
	}
}
