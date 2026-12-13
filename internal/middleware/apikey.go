package middleware

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/model"
)

// APIKeyAuthenticator 校验机器身份并判断配额，由 apikey.Service 实现。
type APIKeyAuthenticator interface {
	Authenticate(ctx context.Context, plain, ip string) (*model.APIKey, error)
	Allow(ctx context.Context, k *model.APIKey) (bool, error)
}

// extractAPIKey 从 X-API-Key 或 Authorization: ApiKey <key> 中取值。
// 不复用 JWT 的 extractToken：两者混用会让「拿用户令牌冒充机器身份」成为可能。
func extractAPIKey(c *gin.Context) string {
	if v := strings.TrimSpace(c.GetHeader("X-API-Key")); v != "" {
		return v
	}
	h := strings.TrimSpace(c.GetHeader("Authorization"))
	if len(h) > 6 && strings.EqualFold(h[:6], "apikey") {
		return strings.TrimSpace(h[6:])
	}
	if len(h) > 7 && strings.EqualFold(h[:7], "api-key") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}
