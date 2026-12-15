package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"
	"golang.org/x/oauth2"

	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/idgen"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/httpc"
)

// oauthFlow 通用 OAuth2 / OIDC 登录流程。
//
// 渠道完全由配置驱动：端点、scope、用户信息字段映射、绑定与注册策略
// 都在 config.OAuthProvider 里声明，新增渠道不需要改代码。
type oauthFlow struct {
	svc       *Service
	providers map[string]*oauthProvider
	order     []string
	client    *httpc.Client
}

type oauthProvider struct {
	spec config.OAuthProvider
	conf oauth2.Config
}

const oauthStatePrefix = "oauth:state:"

// defaultFieldMap 覆盖常见 provider 的字段差异：每个值是一组逗号分隔的
// 候选路径，按顺序取第一个非空结果。用户在 field_map 里可整体覆盖。
var defaultFieldMap = map[string]string{
	"id":             "sub,id,user_id,openid,uid",
	"username":       "preferred_username,login,username,screen_name,name",
	"nickname":       "name,nickname,display_name,login",
	"email":          "email,mail,email_address",
	"avatar":         "picture,avatar_url,avatar,headimgurl",
	"email_verified": "email_verified,verified_email,emailVerified",
}

func newOAuthFlow(svc *Service) *oauthFlow {
	f := &oauthFlow{
		svc: svc, providers: make(map[string]*oauthProvider),
		client: httpc.New("oauth.provider", 10*time.Second),
	}
	if !svc.cfg.OAuth.Enabled {
		return f
	}
	for _, p := range svc.cfg.OAuth.Providers {
		name := strings.ToLower(strings.TrimSpace(p.Name))
		if !p.Active() {
			if p.Enabled {
				svc.log.Warn("OAuth 渠道配置不完整，已跳过", zap.String("provider", name))
			}
			continue
		}
		style := oauth2.AuthStyleAutoDetect
		switch strings.ToLower(strings.TrimSpace(p.AuthStyle)) {
		case "in_header":
			style = oauth2.AuthStyleInHeader
		case "in_params":
			style = oauth2.AuthStyleInParams
		}
		f.providers[name] = &oauthProvider{
			spec: p,
			conf: oauth2.Config{
				ClientID: p.ClientID, ClientSecret: p.ClientSecret,
				Endpoint: oauth2.Endpoint{AuthURL: p.AuthURL, TokenURL: p.TokenURL, AuthStyle: style},
				Scopes:   p.Scopes,
			},
		}
		f.order = append(f.order, name)
		svc.log.Info("已启用 OAuth 渠道", zap.String("provider", name),
			zap.Strings("scopes", p.Scopes))
	}
	return f
}

// OAuthProviderView 登录页可公开使用的渠道信息（不含任何凭据）。
type OAuthProviderView struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Icon  string `json:"icon,omitempty"`
}

// Providers 返回启用中的渠道列表，保持配置顺序。
func (f *oauthFlow) Providers() []OAuthProviderView {
	out := make([]OAuthProviderView, 0, len(f.order))
	for _, n := range f.order {
		p := f.providers[n]
		label := strings.TrimSpace(p.spec.Label)
		if label == "" {
			label = strings.ToUpper(n[:1]) + n[1:]
		}
		out = append(out, OAuthProviderView{Name: n, Label: label, Icon: p.spec.Icon})
	}
	return out
}

func (f *oauthFlow) Enabled() bool { return len(f.order) > 0 }

func (f *oauthFlow) provider(name string) (*oauthProvider, error) {
	p, ok := f.providers[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return nil, errs.NotFound("未启用该第三方登录渠道")
	}
	return p, nil
}

type oauthState struct {
	Provider  string `json:"provider"`
	Mode      string `json:"mode"` // login / bind
	UserID    string `json:"userId,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

// Authorize 生成授权地址与一次性 state。
func (f *oauthFlow) Authorize(ctx context.Context, name, mode, userID, redirectURI string) (string, string, error) {
	p, err := f.provider(name)
	if err != nil {
		return "", "", err
	}
	conf := p.conf
	conf.RedirectURL = redirectURI
	state := idgen.Token(24)
	payload, _ := json.Marshal(oauthState{
		Provider: strings.ToLower(name), Mode: mode, UserID: userID,
		CreatedAt: time.Now().Unix(),
	})
	if err := f.svc.cache.Set(ctx, oauthStatePrefix+state, payload, f.svc.cfg.OAuth.StateTTL); err != nil {
		return "", "", errs.Internal("登录状态保存失败")
	}
	opts := make([]oauth2.AuthCodeOption, 0, len(p.spec.ExtraAuth))
	for k, v := range p.spec.ExtraAuth {
		opts = append(opts, oauth2.SetAuthURLParam(k, v))
	}
	authURL := conf.AuthCodeURL(state, opts...)
	// 微信扫码登录要求授权地址带 #wechat_redirect 片段，标准 oauth2 库不会生成。
	if p.spec.AuthorizeSuffix != "" {
		authURL += p.spec.AuthorizeSuffix
	}
	return authURL, state, nil
}

// tokenResult 令牌交换结果。Extras 保存微信 openid/unionid 等非标准字段，供用户信息阶段使用。
type tokenResult struct {
	AccessToken string
	Extras      map[string]string
}

// exchange 完成授权码换令牌。standard 走 oauth2 库；wechat/qq 走厂商协议。
func (f *oauthFlow) exchange(ctx context.Context, p *oauthProvider, code, redirectURI string) (*tokenResult, error) {
	protocol := strings.ToLower(strings.TrimSpace(p.spec.Protocol))
	if protocol == "" || protocol == "standard" {
		conf := p.conf
		conf.RedirectURL = redirectURI
		tok, err := conf.Exchange(ctx, code)
		if err != nil {
			return nil, errs.BadRequest("第三方授权失败，请重试")
		}
		return &tokenResult{AccessToken: tok.AccessToken, Extras: map[string]string{}}, nil
	}

	q := url.Values{}
	for k, v := range p.spec.ExtraTokenParams {
		q.Set(k, v)
	}
	if protocol == "wechat" {
		q.Set("appid", p.spec.ClientID)
		q.Set("secret", p.spec.ClientSecret)
	} else if protocol == "qq" {
		q.Set("client_id", p.spec.ClientID)
		q.Set("client_secret", p.spec.ClientSecret)
		if q.Get("fmt") == "" {
			q.Set("fmt", "json")
		}
	}
	q.Set("code", code)
	q.Set("grant_type", "authorization_code")

	endpoint := p.spec.TokenURL
	method := http.MethodPost
	var form []byte
	header := http.Header{}
	header.Set("Accept", "application/json")
	if p.spec.TokenParamsInQuery {
		method = http.MethodGet
		if strings.Contains(endpoint, "?") {
			endpoint += "&" + q.Encode()
		} else {
			endpoint += "?" + q.Encode()
		}
	} else {
		form = []byte(q.Encode())
		header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	// 统一出站客户端：链路注入与耗时指标在这里完成。
	data, _, err := f.client.Do(ctx, method, endpoint, header, form)
	if err != nil {
		return nil, errs.BadRequest("第三方授权失败，请重试")
	}
	// 微信/QQ 把业务错误藏在 HTTP 200 的响应体里，必须解析 errcode/ret。
	vals := map[string]any{}
	if json.Unmarshal(data, &vals) != nil || len(vals) == 0 {
		parsed, e := url.ParseQuery(string(data))
		if e != nil {
			return nil, errs.BadRequest("第三方授权结果格式不正确")
		}
		vals = map[string]any{}
		for k, v := range parsed {
			if len(v) > 0 {
				vals[k] = v[0]
			}
		}
	}
	if codeVal := stringVal(vals["errcode"]); codeVal != "" && codeVal != "0" {
		return nil, errs.BadRequest(stringVal(vals["errmsg"]) + "（" + codeVal + "）")
	}
	if ret := stringVal(vals["ret"]); ret != "" && ret != "0" {
		return nil, errs.BadRequest("第三方授权失败（" + ret + "）")
	}
	access := stringVal(vals["access_token"])
	if access == "" {
		return nil, errs.BadRequest("第三方授权失败，未返回访问令牌")
	}
	extras := map[string]string{"client_id": p.spec.ClientID}
	for k, v := range vals {
		if s, ok := v.(string); ok {
			extras[k] = s
		}
	}
	return &tokenResult{AccessToken: access, Extras: extras}, nil
}

// OAuthCallbackResult 回调结果；绑定模式不签发令牌。
type OAuthCallbackResult struct {
	Mode     string     `json:"mode"`
	Provider string     `json:"provider"`
	Token    *TokenPair `json:"token,omitempty"`
	User     *UserInfo  `json:"user,omitempty"`
	Message  string     `json:"message,omitempty"`
}

type oauthProfile struct {
	Subject       string
	Username      string
	Nickname      string
	Email         string
	Avatar        string
	EmailVerified bool
	Raw           []byte
}
