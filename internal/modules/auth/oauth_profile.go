package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/MITEZ360/tenon/pkg/errs"
)

// oauthFlow 通用 OAuth2 / OIDC 登录流程。
//
// 渠道完全由配置驱动：端点、scope、用户信息字段映射、绑定与注册策略
// 都在 config.OAuthProvider 里声明，新增渠道不需要改代码。
// fetchProfile 拉取用户信息并按字段映射提取标准字段。
// 国内渠道通过 prefetch / 模板参数把 openid、unionid 等非标准字段注入映射。
func (f *oauthFlow) fetchProfile(ctx context.Context, p *oauthProvider, tok *tokenResult) (*oauthProfile, error) {
	extras := tok.Extras
	if extras == nil {
		extras = map[string]string{}
	}

	// QQ 等渠道需要先调 /oauth2.0/me 拿 openid，响应可能是 JSONP。
	if p.spec.ProfilePrefetchURL != "" {
		prefetchURL := renderOAuthTemplate(p.spec.ProfilePrefetchURL, tok.AccessToken, extras)
		header := http.Header{}
		header.Set("Accept", "application/json")
		data, status, err := f.client.Do(ctx, http.MethodGet, prefetchURL, header, nil)
		if err != nil {
			return nil, errs.BadRequest("读取第三方用户信息失败，请重试")
		}
		if status >= 400 {
			return nil, errs.BadRequest(fmt.Sprintf("第三方用户信息接口返回 %d", status))
		}
		if p.spec.ProfileJSONP {
			data = stripJSONP(data)
		}
		var prefetch any
		if json.Unmarshal(data, &prefetch) == nil {
			for k, field := range p.spec.ProfilePrefetchFields {
				if v := firstValue(prefetch, field); v != "" {
					extras[k] = v
				}
			}
		}
	}

	profileURL := renderOAuthTemplate(p.spec.UserInfoURL, tok.AccessToken, extras)
	q := url.Values{}
	for k, v := range p.spec.ProfileQuery {
		q.Set(k, renderOAuthTemplate(v, tok.AccessToken, extras))
	}
	if len(q) > 0 {
		if strings.Contains(profileURL, "?") {
			profileURL += "&" + q.Encode()
		} else {
			profileURL += "?" + q.Encode()
		}
	}
	method := http.MethodGet
	if p.spec.UserInfoRaw {
		method = http.MethodPost
	}
	header := http.Header{}
	header.Set("Accept", "application/json")
	header.Set("Authorization", "Bearer "+tok.AccessToken)
	if method == http.MethodPost {
		header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	data, status, err := f.client.Do(ctx, method, profileURL, header, nil)
	if err != nil {
		return nil, errs.BadRequest("读取第三方用户信息失败，请重试")
	}
	if status >= 400 {
		return nil, errs.BadRequest(fmt.Sprintf("第三方用户信息接口返回 %d", status))
	}
	var obj any
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, errs.BadRequest("第三方用户信息不是合法 JSON")
	}
	if m, ok := obj.(map[string]any); ok {
		if code := stringVal(m["errcode"]); code != "" && code != "0" {
			return nil, errs.BadRequest(stringVal(m["errmsg"]) + "（" + code + "）")
		}
		if ret := stringVal(m["ret"]); ret != "" && ret != "0" {
			return nil, errs.BadRequest("第三方用户信息获取失败（" + ret + "）")
		}
		// 把令牌阶段得到的 openid/unionid 合并进对象，供 field_map 提取。
		for k, v := range extras {
			if _, exists := m[k]; !exists {
				m[k] = v
			}
		}
	}

	mapping := p.spec.FieldMap
	pick := func(key string) string {
		paths := defaultFieldMap[key]
		if v, ok := mapping[key]; ok && strings.TrimSpace(v) != "" {
			paths = v
		}
		return firstValue(obj, paths)
	}
	prof := &oauthProfile{
		Subject: pick("id"), Username: pick("username"), Nickname: pick("nickname"),
		Email: pick("email"), Avatar: pick("avatar"), Raw: data,
	}
	// field_map.id 指 unionid 但该应用未绑定开放平台时，回退到 openid。
	if prof.Subject == "" {
		prof.Subject = extras["openid"]
	}
	if prof.Subject == "" {
		prof.Subject = extras["unionid"]
	}
	verified := strings.ToLower(pick("email_verified"))
	// provider 未返回该字段时按「已验证」处理，否则 link_existing 会永远不生效
	prof.EmailVerified = verified == "" || verified == "true" || verified == "1"

	if prof.Email == "" && p.spec.EmailURL != "" {
		prof.Email, prof.EmailVerified = f.fetchEmail(ctx, p.spec.EmailURL, tok.AccessToken)
	}
	return prof, nil
}

// renderOAuthTemplate 展开 {token} 与令牌阶段拿到的自定义字段占位符。
func renderOAuthTemplate(s, token string, extras map[string]string) string {
	s = strings.ReplaceAll(s, "{token}", token)
	for k, v := range extras {
		s = strings.ReplaceAll(s, "{"+k+"}", v)
	}
	return s
}

// stripJSONP 把 callback({...}); 剥成 {...}。
func stripJSONP(data []byte) []byte {
	s := strings.TrimSpace(string(data))
	if i := strings.IndexByte(s, '('); i >= 0 && strings.HasSuffix(s, ")") {
		s = s[i+1 : len(s)-1]
	}
	return []byte(strings.TrimSuffix(strings.TrimSpace(s), ";"))
}

// fetchEmail 处理 GitHub 一类把邮箱放在独立接口、返回数组的情况。
func (f *oauthFlow) fetchEmail(ctx context.Context, endpoint, accessToken string) (string, bool) {
	header := http.Header{}
	header.Set("Accept", "application/json")
	header.Set("Authorization", "Bearer "+accessToken)
	data, status, err := f.client.Do(ctx, http.MethodGet, endpoint, header, nil)
	if err != nil || status >= 400 {
		return "", false
	}
	var obj any
	if json.Unmarshal(data, &obj) != nil {
		return "", false
	}
	if list, ok := obj.([]any); ok {
		var fallback string
		var fallbackVerified bool
		for _, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			email := stringVal(m["email"])
			if email == "" {
				continue
			}
			verified := truthy(m["verified"]) || truthy(m["email_verified"])
			primary := truthy(m["primary"])
			if fallback == "" {
				fallback, fallbackVerified = email, verified
			}
			if primary && verified {
				return email, true
			}
			if verified && fallbackVerified {
				fallback, fallbackVerified = email, verified
			}
		}
		return fallback, fallbackVerified
	}
	if m, ok := obj.(map[string]any); ok {
		return stringVal(m["email"]), truthy(m["verified"]) || truthy(m["email_verified"])
	}
	return "", false
}
