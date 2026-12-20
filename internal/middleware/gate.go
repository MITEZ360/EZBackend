package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/pkg/response"
	"github.com/MITEZ360/tenon/pkg/utils"
)

// GateDeps 是统一鉴权中间件的依赖。
type GateDeps struct {
	Auth     AuthDeps
	APIKey   APIKeyAuthenticator
	Resolver *routekit.Resolver
	// TrustProxy 决定取客户端 IP 的方式，密钥的 IP 白名单与配额要用。
	TrustProxy bool
}

// AuthGate 按每条路由当前生效的策略做鉴权。
//
// 为什么不把校验挂进处理器链：策略要能在后台热改。挂在链上就意味着改了
// 必须重建引擎；改成一个按路由解析的中间件，覆盖表一变下一个请求立刻生效。
//
// 策略优先取后台覆盖，取不到就用代码声明的默认值；两者都没有时拒绝请求——
// 这是 fail-closed 的最后一环，宁可 403 也不能让一个没人知道权限的接口通过。
func AuthGate(d GateDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if d.Resolver == nil {
			// 没接策略（只可能出现在单元测试里）：保持原有链路行为。
			c.Next()
			return
		}
		pol, _, ok := d.Resolver.Resolve(c.Request.Method, c.FullPath())
		if !ok {
			response.FailMsg(c, http.StatusForbidden, 40300, "该接口未声明鉴权策略，已拒绝访问")
			return
		}

		switch pol.Kind {
		case routekit.KindAnon, routekit.KindPublic:
			// 匿名接口也顺手解析身份：登录用户访问公开内容时，页面要能显示
			// "已登录"状态，依赖登录态做可选增强的接口（如资讯会员内容判定）
			// 也能拿到身份。任何失败都不拦截。
			if id, _ := parseUser(c, d.Auth); id != nil {
				setIdentity(c, id)
			}
			c.Next()

		case routekit.KindSelf:
			// 开放分组没有用户会话这一层：面向程序调用方，只认 API 密钥。
			// 这里若走 attachAny，会把"缺密钥"报成"请先登录"，也允许用户令牌
			// 冒充机器调用方。
			if pol.Group == routekit.GroupOpen {
				if attachKey(c, d) == nil {
					return
				}
			} else if attachAny(c, d) == nil {
				return
			}
			c.Next()

		case routekit.KindPerm:
			id := attachAny(c, d)
			if id == nil {
				return
			}
			if !id.Super && !id.Has(pol.Perm) {
				response.FailMsg(c, http.StatusForbidden, 40300, "无权访问该资源")
				return
			}
			c.Next()

		case routekit.KindAPIKey:
			// 只认密钥：用户令牌即使合法也拒绝，避免一次令牌泄露就能往数据
			// 管道里灌内容。
			id := attachKey(c, d)
			if id == nil {
				return
			}
			if pol.Perm != "" && !id.Has(pol.Perm) {
				response.FailMsg(c, http.StatusForbidden, 40300, "该密钥无权访问此接口")
				return
			}
			c.Next()

		default:
			response.FailMsg(c, http.StatusForbidden, 40300, "该接口的鉴权策略无效，已拒绝访问")
		}
	}
}

// attachAny 依次尝试用户令牌与 API 密钥，任一成功即写入身份并返回。
//
// 顺序是"用户优先"：浏览器带来的总是令牌，先试它能让绝大多数请求一次命中。
func attachAny(c *gin.Context, d GateDeps) *authn.Identity {
	id, f := parseUser(c, d.Auth)
	if id != nil {
		return setIdentity(c, id)
	}
	if f != nil && f.status >= http.StatusInternalServerError {
		// 会话校验故障属于系统错误，不再退回密钥尝试。
		respondFail(c, f)
		return nil
	}
	if key := extractAPIKey(c); key != "" {
		return verifyKey(c, d, key)
	}
	// 到这里说明既没有有效令牌也没有密钥。
	if f != nil {
		// 带了令牌但解析失败：按令牌错误回，别让用户以为是没登录。
		respondFail(c, f)
		return nil
	}
	response.FailMsg(c, http.StatusUnauthorized, 40100, "请先登录")
	return nil
}

// attachKey 只接受 API 密钥。
func attachKey(c *gin.Context, d GateDeps) *authn.Identity {
	key := extractAPIKey(c)
	if key == "" {
		response.FailMsg(c, http.StatusUnauthorized, 40107, "缺少 API 密钥")
		return nil
	}
	return verifyKey(c, d, key)
}

// verifyKey 校验密钥并写入身份，失败时已写响应。
func verifyKey(c *gin.Context, d GateDeps, plain string) *authn.Identity {
	if d.APIKey == nil {
		response.FailMsg(c, http.StatusUnauthorized, 40107, "本服务未启用 API 密钥鉴权")
		return nil
	}
	ip := utils.ClientIP(c, d.TrustProxy)
	k, err := d.APIKey.Authenticate(c.Request.Context(), plain, ip)
	if err != nil {
		response.Fail(c, err)
		return nil
	}
	if ok, err := d.APIKey.Allow(c.Request.Context(), k); err != nil {
		// 配额统计故障不拦截业务，与限流中间件的降级策略保持一致。
		_ = ok
	} else if !ok {
		c.Header("Retry-After", "1")
		response.FailMsg(c, http.StatusTooManyRequests, 42900, "调用配额已用完，请稍后再试")
		return nil
	}

	id := &authn.Identity{
		UserID:   "ak:" + k.ID,
		Username: k.Name,
		Nickname: k.Name,
		Kind:     authn.KindService,
		APIKeyID: k.ID,
		Perms:    make(map[string]struct{}, len(k.Scopes)),
	}
	for _, sc := range k.Scopes {
		id.Perms[sc] = struct{}{}
	}
	c.Set("api_key_id", k.ID)
	return setIdentity(c, id)
}

// fail 描述一次身份解析失败，status 用于区分"没登录"与"系统故障"。
type fail struct {
	status int
	code   int
	msg    string
}

// parseUser 解析访问令牌并加载身份。失败不写响应，由调用方决定如何处理。
func parseUser(c *gin.Context, d AuthDeps) (*authn.Identity, *fail) {
	if looksLikeKey(c) {
		// 请求头里装的是密钥，交给密钥分支处理，不要当令牌解析。
		return nil, nil
	}
	token := extractToken(c)
	if token == "" {
		return nil, nil
	}
	claims, err := d.JWT.Parse(token)
	if err != nil {
		if err == authn.ErrTokenExpired {
			return nil, &fail{http.StatusUnauthorized, 40101, "登录已过期，请重新登录"}
		}
		return nil, &fail{http.StatusUnauthorized, 40102, "登录凭证无效"}
	}
	if d.Sessions != nil && claims.SessionID != "" {
		ok, err := d.Sessions.ValidateSession(c.Request.Context(), claims.SessionID, claims.UserID)
		if err != nil {
			return nil, &fail{http.StatusInternalServerError, 50000, "会话校验失败"}
		}
		if !ok {
			return nil, &fail{http.StatusUnauthorized, 40102, "登录状态已失效，请重新登录"}
		}
	}
	identity, err := d.Authz.Load(c.Request.Context(), claims.UserID)
	if err != nil {
		return nil, &fail{http.StatusUnauthorized, 40102, err.Error()}
	}
	identity.SessionID = claims.SessionID
	identity.PasswordReset = claims.PasswordReset
	return identity, nil
}

func setIdentity(c *gin.Context, id *authn.Identity) *authn.Identity {
	c.Set("identity", id)
	c.Set("user_id", id.UserID)
	c.Set("username", id.Username)
	return id
}

func respondFail(c *gin.Context, f *fail) {
	response.FailMsg(c, f.status, f.code, f.msg)
}

// looksLikeKey 判断 Authorization 头是否装的是 API 密钥而不是用户令牌。
//
// 两种凭据共用一个请求头时必须先分流，否则 JWT 解析器会把密钥当令牌解析，
// 白白多一次失败路径。
func looksLikeKey(c *gin.Context) bool {
	h := strings.TrimSpace(c.GetHeader("Authorization"))
	return strings.HasPrefix(strings.ToLower(h), "apikey") || strings.HasPrefix(strings.ToLower(h), "api-key")
}
