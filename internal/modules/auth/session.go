package auth

import (
	"context"
	"net/http"
	"time"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/crypto"
	"github.com/MITEZ360/tenon/internal/platform/idgen"
	"github.com/MITEZ360/tenon/pkg/errs"
	"github.com/MITEZ360/tenon/pkg/utils"
	"gorm.io/gorm"
)

func (s *Service) issueSession(ctx context.Context, user *model.User, meta ClientMeta) (*TokenPair, error) {
	pair, sid, err := s.buildSession(ctx, s.db, user, meta)
	if err != nil {
		return nil, err
	}
	_ = s.cache.Set(ctx, "sess:"+sid, []byte(user.ID), s.jwt.RefreshTTL())
	return pair, nil
}

// buildSession 在指定连接/事务上创建会话并签发令牌；缓存写入由调用方在
// 事务提交后执行。拆出来是为了让登录成功路径把会话、登录统计与登录日志
// 合并进同一事务，减少 SQLite 写锁争用。
func (s *Service) buildSession(ctx context.Context, tx *gorm.DB, user *model.User, meta ClientMeta) (*TokenPair, string, error) {
	sid := idgen.Next()
	refresh := idgen.Token(32)
	expires := time.Now().Add(s.jwt.RefreshTTL())
	sess := &model.Session{
		ID: sid, UserID: user.ID, RefreshHash: crypto.SHA256(refresh),
		UserAgent: utils.Truncate(meta.UA, 240), IP: meta.IP,
		Browser: meta.Browser, OS: meta.OS,
		ExpiresAt: expires, LastSeenAt: time.Now(), CreatedAt: time.Now(),
	}
	if err := tx.WithContext(ctx).Create(sess).Error; err != nil {
		return nil, "", err
	}

	_, _, rp, _ := s.loadRolesAndPerms(ctx, user)
	access, exp, err := s.jwt.Issue(authn.Claims{
		UserID: user.ID, Username: user.Username, Nickname: user.Nickname,
		DeptID: user.DeptID, Super: user.IsSuper, SessionID: sid, Roles: rp.roles,
		PasswordReset: user.PasswordReset,
	})
	if err != nil {
		return nil, "", err
	}
	return &TokenPair{
		AccessToken: access, RefreshToken: refresh, TokenType: "Bearer",
		ExpiresIn: int64(time.Until(exp).Seconds()),
	}, sid, nil
}

// Refresh 使用刷新令牌换取新的访问令牌（同时轮换刷新令牌）。
func (s *Service) Refresh(ctx context.Context, refreshToken string) (*TokenPair, error) {
	if refreshToken == "" {
		return nil, errs.Unauthorized("刷新令牌不能为空")
	}
	hash := crypto.SHA256(refreshToken)
	var sess model.Session
	if err := s.db.WithContext(ctx).Where("refresh_hash = ? AND revoked = ?", hash, false).First(&sess).Error; err != nil {
		return nil, errs.New(http.StatusUnauthorized, errs.CodeTokenInvalid, "刷新令牌无效")
	}
	if sess.ExpiresAt.Before(time.Now()) {
		return nil, errs.New(http.StatusUnauthorized, errs.CodeTokenExpired, "登录已过期，请重新登录")
	}
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, "id = ?", sess.UserID).Error; err != nil {
		return nil, errs.New(http.StatusUnauthorized, errs.CodeTokenInvalid, "账号不存在")
	}
	if user.Status != model.StatusEnabled {
		return nil, errs.Forbidden("账号已被禁用")
	}

	newRefresh := idgen.Token(32)
	// 条件更新保证同一 refreshToken 只能成功轮换一次；并发请求中失败方返回 401，
	// 避免两个响应各自签发令牌、较早返回的 refreshToken 立即失效。
	res := s.db.WithContext(ctx).Model(&model.Session{}).
		Where("id = ? AND refresh_hash = ? AND revoked = ?", sess.ID, hash, false).
		Updates(map[string]any{"refresh_hash": crypto.SHA256(newRefresh), "last_seen_at": time.Now()})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, errs.New(http.StatusUnauthorized, errs.CodeTokenInvalid, "刷新令牌已失效，请重新登录")
	}
	_ = s.cache.Set(ctx, "sess:"+sess.ID, []byte(user.ID), s.jwt.RefreshTTL())

	_, _, rp, _ := s.loadRolesAndPerms(ctx, &user)
	access, exp, err := s.jwt.Issue(authn.Claims{
		UserID: user.ID, Username: user.Username, Nickname: user.Nickname,
		DeptID: user.DeptID, Super: user.IsSuper, SessionID: sess.ID, Roles: rp.roles,
		PasswordReset: user.PasswordReset,
	})
	if err != nil {
		return nil, err
	}
	return &TokenPair{AccessToken: access, RefreshToken: newRefresh, TokenType: "Bearer",
		ExpiresIn: int64(time.Until(exp).Seconds())}, nil
}

// Logout 登出并吊销当前会话。
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return nil
	}
	s.db.WithContext(ctx).Model(&model.Session{}).Where("id = ?", sessionID).Update("revoked", true)
	_ = s.cache.Delete(ctx, "sess:"+sessionID)
	return nil
}

// ValidateSession 校验会话有效性（缓存优先，失效后回源数据库）。
func (s *Service) ValidateSession(ctx context.Context, sessionID, userID string) (bool, error) {
	if sessionID == "" {
		return true, nil
	}
	if b, err := s.cache.Get(ctx, "sess:"+sessionID); err == nil {
		return string(b) == userID, nil
	}
	var sess model.Session
	err := s.db.WithContext(ctx).Select("id", "user_id", "revoked", "expires_at").
		First(&sess, "id = ?", sessionID).Error
	if err != nil {
		return false, nil
	}
	if sess.Revoked || sess.ExpiresAt.Before(time.Now()) || sess.UserID != userID {
		return false, nil
	}
	ttl := time.Until(sess.ExpiresAt)
	if ttl > 0 {
		_ = s.cache.Set(ctx, "sess:"+sessionID, []byte(userID), ttl)
	}
	return true, nil
}

// RefreshTTL 返回刷新令牌有效期，供 cnauth 写入 HttpOnly Cookie。
func (s *Service) RefreshTTL() time.Duration { return s.jwt.RefreshTTL() }

// Sessions 返回用户在线会话。
func (s *Service) Sessions(ctx context.Context, userID, currentID string) ([]*SessionInfo, error) {
	var list []model.Session
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND revoked = ? AND expires_at > ?", userID, false, time.Now()).
		Order("last_seen_at DESC").Find(&list).Error; err != nil {
		return nil, err
	}
	out := make([]*SessionInfo, 0, len(list))
	for _, ss := range list {
		out = append(out, &SessionInfo{
			ID: ss.ID, IP: ss.IP, Location: ss.Location, Browser: ss.Browser, OS: ss.OS,
			UserAgent: ss.UserAgent, LastSeenAt: ss.LastSeenAt, CreatedAt: ss.CreatedAt,
			Current: ss.ID == currentID,
		})
	}
	return out, nil
}

// RevokeSession 踢下线指定会话（仅限本人）。
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID string) error {
	res := s.db.WithContext(ctx).Model(&model.Session{}).
		Where("id = ? AND user_id = ?", sessionID, userID).Update("revoked", true)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errs.NotFound("会话不存在")
	}
	_ = s.cache.Delete(ctx, "sess:"+sessionID)
	return nil
}

// RevokeUserSessions 作废该用户的全部会话，并同步清理会话缓存。
//
// 收口到一处的原因：撤销会话要同时改两处状态（sessions 表 + sess: 缓存），
// 少改一处就是「密码已经重置、旧令牌还能用」的静默漏洞。登出、改密、
// 管理员重置口令、重置两步验证、单点登录开关全部走这里。
func (s *Service) RevokeUserSessions(ctx context.Context, userID string) error {
	if userID == "" {
		return nil
	}
	var ids []string
	if err := s.db.WithContext(ctx).Model(&model.Session{}).
		Where("user_id = ? AND revoked = ?", userID, false).
		Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if err := s.db.WithContext(ctx).Model(&model.Session{}).
		Where("id IN ?", ids).Update("revoked", true).Error; err != nil {
		return err
	}
	for _, id := range ids {
		_ = s.cache.Delete(ctx, "sess:"+id)
	}
	return nil
}
