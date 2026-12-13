package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/crypto"
	"github.com/MITEZ360/tenon/internal/testkit"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// 本文件用替身模拟「依赖坏了」的场景。
//
// 这类分支平时测不到：真 Redis 不能为了测试停掉，真数据库也不能为了测试报错。
// 但它们恰恰最容易写错——把错误吞掉当成功、或反过来把用户挡在门外。

// 缓存整体不可用时，登录与鉴权必须降级到数据库，而不是让所有人都登不上。
func TestDegradedCacheLoginStillWorks(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "cache-down")

	down := testkit.NewCache().Block("all")
	h.Service.cache = down

	pair, info, err := h.Login(ctx, &LoginInput{Username: "cache-down", Password: testPassword}, meta())
	wantOK(t, err)
	if pair.AccessToken == "" || info.Username != "cache-down" {
		t.Fatalf("缓存不可用时登录仍应成功: %+v %+v", pair, info)
	}

	sid := sessionIDFromToken(t, h, pair.AccessToken)
	// 会话校验要回源数据库：缓存读不到不等于会话无效。
	if ok, err := h.ValidateSession(ctx, sid, u.ID); err != nil || !ok {
		t.Fatalf("缓存不可用时应回源判定有效: ok=%v err=%v", ok, err)
	}
	// 登出也必须生效（吊销写库，缓存删不掉不影响结论）。
	wantOK(t, h.Logout(ctx, sid))
	if ok, _ := h.ValidateSession(ctx, sid, u.ID); ok {
		t.Fatal("登出后即便缓存不可用也不应再通过校验")
	}

	// 已知取舍：失败计数也落在缓存里，缓存挂了就没有登录限流。
	// 这里显式钉住这个行为——哪天要改成「缓存不可用时直接拒绝登录」，
	// 必须是有意改的，而不是顺手改掉。
	if locked, _ := h.failureState(ctx, "cache-down", ""); locked {
		t.Fatal("缓存不可用时不应凭空判定账号锁定")
	}
}

// 数据库查询失败时，登录必须返回错误而不是签发一个没有用户信息的令牌。
func TestDegradedDBQueryFailureOnLogin(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	newUser(t, h.db, "db-down")

	// 只让用户表的查询失败，其余（日志、会话）保持正常：
	// 这样能确认错误确实来自「读不到用户」，而不是别处连带失败。
	testkit.FailTable(h.db, "query", "sys_user", errors.New("db: connection refused"))

	_, _, err := h.Login(ctx, &LoginInput{Username: "db-down", Password: testPassword}, meta())
	if err == nil {
		t.Fatal("读用户失败时不能登录成功")
	}
	// 不能把底层错误翻译成「用户名或密码错误」，否则运维会去查密码而不是查数据库。
	e := errs.From(err)
	if e != nil && e.Code == errs.CodeUnauthorized {
		t.Fatalf("数据库故障不应伪装成凭据错误: %+v", e)
	}

	var n int64
	if err := h.db.Model(&model.Session{}).Count(&n).Error; err != nil {
		t.Fatalf("统计会话失败: %v", err)
	}
	if n != 0 {
		t.Fatalf("失败时不该留下会话，实际 %d 个", n)
	}
}

// 改密写库失败时必须原样返回错误，且口令保持原样（不能半改）。
func TestDegradedUpdateFailureOnChangePassword(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "pwd-fail")

	testkit.FailTable(h.db, "update", "sys_user", errors.New("db: disk full"))

	err := h.ChangePassword(ctx, u.ID, "s1", &ChangePasswordInput{
		OldPassword: testPassword, NewPassword: "NewPassw0rd",
	})
	if err == nil {
		t.Fatal("写库失败时不能返回成功")
	}

	var got model.User
	if err := h.db.First(&got, "id = ?", u.ID).Error; err != nil {
		t.Fatalf("读用户失败: %v", err)
	}
	// 口令哈希不能变：前端提示「修改成功」而实际没改，是最难排查的一类问题。
	if !authn.CheckPassword(got.Password, testPassword) {
		t.Fatal("写库失败时口令不应被改动")
	}
}

// 刷新令牌的轮换写库失败时，不能返回新令牌：否则旧令牌仍然有效、
// 新令牌却已经发出，同一会话会出现两个可用刷新令牌。
func TestDegradedUpdateFailureOnRefresh(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	newUser(t, h.db, "refresh-fail")

	pair, _, err := h.Login(ctx, &LoginInput{Username: "refresh-fail", Password: testPassword}, meta())
	wantOK(t, err)

	testkit.FailTable(h.db, "update", "sys_session", errors.New("db: timeout"))
	if _, err := h.Refresh(ctx, pair.RefreshToken); err == nil {
		t.Fatal("轮换写库失败时不能返回新令牌")
	}

	// 旧令牌仍可用：因为它确实没有被轮换掉。
	var n int64
	if err := h.db.Model(&model.Session{}).
		Where("refresh_hash = ?", crypto.SHA256(pair.RefreshToken)).Count(&n).Error; err != nil {
		t.Fatalf("统计会话失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("旧刷新令牌应保持有效，实际匹配 %d 条", n)
	}
}

// 审计写不进去（表坏）不能影响主流程：这条在 service_test 里也钉过一次，
// 这里换成「查询失败」再确认一次降级方向。
func TestDegradedAuditLogDoesNotBlock(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	newUser(t, h.db, "audit-down")

	testkit.FailTable(h.db, "create", "sys_login_log", errors.New("db: locked"))

	pair, _, err := h.Login(ctx, &LoginInput{Username: "audit-down", Password: testPassword}, meta())
	wantOK(t, err)
	if pair.AccessToken == "" {
		t.Fatal("审计写失败不应影响登录")
	}
}

// 缓存里的会话键过期后要能回源，且回源成功要重新写回缓存。
func TestDegradedCacheMissRehydrates(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := newUser(t, h.db, "rehydrate")

	tc := testkit.NewCache()
	h.Service.cache = tc

	pair, _, err := h.Login(ctx, &LoginInput{Username: "rehydrate", Password: testPassword}, meta())
	wantOK(t, err)
	sid := sessionIDFromToken(t, h, pair.AccessToken)

	tc.ExpireAll() // 模拟 TTL 到点
	before := tc.Calls("set")
	if ok, _ := h.ValidateSession(ctx, sid, u.ID); !ok {
		t.Fatal("缓存过期后应回源判定有效")
	}
	if tc.Calls("set") <= before {
		t.Fatal("回源成功后应把结论重新写回缓存")
	}

	// 过期的键不能让「已吊销」被掩盖：先从库里吊销，再清缓存。
	if err := h.db.Model(&model.Session{}).Where("id = ?", sid).
		Update("revoked", true).Error; err != nil {
		t.Fatalf("吊销会话失败: %v", err)
	}
	tc.ExpireAll()
	if ok, _ := h.ValidateSession(ctx, sid, u.ID); ok {
		t.Fatal("库中已吊销的会话不应因缓存回源而变有效")
	}
}
