package auth

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// oauthFlow 通用 OAuth2 / OIDC 登录流程。
//
// 渠道完全由配置驱动：端点、scope、用户信息字段映射、绑定与注册策略
// 都在 config.OAuthProvider 里声明，新增渠道不需要改代码。
// Bind 把当前登录用户与外部账号建立绑定（发起绑定授权时调用）。
func (f *oauthFlow) Bindings(ctx context.Context, userID string) ([]model.UserOAuthBinding, error) {
	var list []model.UserOAuthBinding
	err := f.svc.db.WithContext(ctx).Where("user_id = ?", userID).
		Order("created_at DESC").Find(&list).Error
	return list, err
}

// Unbind 解绑；物理删除以免软删除行继续占用 (provider, subject) 唯一键。
func (f *oauthFlow) Unbind(ctx context.Context, userID, provider string) error {
	res := f.svc.db.WithContext(ctx).Unscoped().
		Where("user_id = ? AND provider = ?", userID, strings.ToLower(provider)).
		Delete(&model.UserOAuthBinding{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("未找到绑定记录")
	}
	return nil
}

// ---- JSON 字段提取工具 ----

func firstValue(obj any, paths string) string {
	for _, path := range strings.Split(paths, ",") {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		if v := stringVal(lookupJSON(obj, path)); v != "" {
			return v
		}
	}
	return ""
}

// lookupJSON 支持点路径与数组下标，如 "emails.0.value" 或 "response.user.id"。
func lookupJSON(v any, path string) any {
	cur := v
	for _, seg := range strings.Split(path, ".") {
		if seg == "" {
			continue
		}
		switch t := cur.(type) {
		case map[string]any:
			cur = t[seg]
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			cur = t[i]
		default:
			return nil
		}
	}
	return cur
}

func stringVal(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == math.Trunc(t) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case json.Number:
		return t.String()
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

func truthy(v any) bool {
	s := strings.ToLower(stringVal(v))
	return s == "true" || s == "1" || s == "yes"
}

func sanitizeUsername(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), ".-_")
	if out == "" {
		return "oauth_user"
	}
	if len([]rune(out)) > 32 {
		out = string([]rune(out)[:32])
	}
	return out
}

func shorten(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
