package middleware

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
)

// SessionValidator 校验会话是否仍然有效（支持登出、异地登录踢下线）。
type SessionValidator interface {
	ValidateSession(ctx context.Context, sessionID, userID string) (bool, error)
}

// AuthDeps 认证中间件依赖。
type AuthDeps struct {
	JWT      *authn.Manager
	Authz    *authz.Loader
	Sessions SessionValidator
}

func extractToken(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if h != "" {
		if strings.HasPrefix(strings.ToLower(h), "bearer ") {
			return strings.TrimSpace(h[7:])
		}
		return strings.TrimSpace(h)
	}
	// 不接受 URL 查询参数中的令牌：URL 会进入访问日志、浏览器历史和 Referer。
	if ck, err := c.Cookie("tenon_token"); err == nil && ck != "" {
		return ck
	}
	return ""
}

// Identity 返回当前登录主体，未登录返回 nil。
func Identity(c *gin.Context) *authn.Identity {
	if v, ok := c.Get("identity"); ok {
		if id, ok := v.(*authn.Identity); ok {
			return id
		}
	}
	return nil
}

// UserID 返回当前用户 ID。
func UserID(c *gin.Context) string {
	if id := Identity(c); id != nil {
		return id.UserID
	}
	return ""
}

// Username 返回当前用户名。
func Username(c *gin.Context) string {
	if id := Identity(c); id != nil {
		return id.Username
	}
	return ""
}
