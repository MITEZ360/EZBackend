package cacheadmin

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/apitest"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/pkg/errs"
)

func isCode(err error, code int) bool {
	var e *errs.Error
	return errors.As(err, &e) && e.Code == code
}

func newTestService(t *testing.T) (*Service, cache.Cache) {
	t.Helper()
	c, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatalf("创建进程内缓存失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	ctx := context.Background()
	for k, v := range map[string]string{
		"user:1": "alice", "user:2": "bob", "role:1": "admin", "misc": "x",
	} {
		ttl := time.Duration(0)
		if k == "user:2" {
			ttl = time.Minute
		}
		if err := c.Set(ctx, k, []byte(v), ttl); err != nil {
			t.Fatalf("写入缓存失败: %v", err)
		}
	}
	return NewService(c), c
}

func TestOverview(t *testing.T) {
	s, _ := newTestService(t)
	out, err := s.Overview(context.Background())
	if err != nil {
		t.Fatalf("读取概况失败: %v", err)
	}
	if out.Kind != "local" || out.Keys != 4 {
		t.Fatalf("后端类型/键数错误: %+v", out)
	}
	if out.Expiring != 1 || out.Persistent != 3 {
		t.Fatalf("过期/永久键统计错误: expiring=%d persistent=%d", out.Expiring, out.Persistent)
	}
	if out.KeyBytes <= 0 || out.Capacity <= 0 {
		t.Fatalf("应回报内存占用与容量: %+v", out)
	}
	// 命名空间按数量倒序：user 2 个，role 与空命名空间各 1 个
	if len(out.Namespaces) != 3 || out.Namespaces[0].Name != "user" || out.Namespaces[0].Count != 2 {
		t.Fatalf("命名空间排序/计数错误: %+v", out.Namespaces)
	}
}

func TestKeysPagingAndFilters(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()

	page, err := s.Keys(ctx, Query{})
	if err != nil {
		t.Fatalf("查询键列表失败: %v", err)
	}
	if page.Page != 1 || page.PageSize != 20 || page.Total != 4 || len(page.List) != 4 {
		t.Fatalf("默认分页错误: %+v", page)
	}
	// 排序稳定为键名字典序
	if page.List[0].Key != "misc" || page.List[1].Key != "role:1" {
		t.Fatalf("键列表排序错误: %+v", page.List)
	}

	p2, _ := s.Keys(ctx, Query{Page: 2, PageSize: 2})
	if p2.Total != 4 || len(p2.List) != 2 || p2.Page != 2 {
		t.Fatalf("第二页结果错误: %+v", p2)
	}
	// 超界页码返回空列表而不是 panic
	p9, _ := s.Keys(ctx, Query{Page: 9, PageSize: 2})
	if len(p9.List) != 0 || p9.Total != 4 {
		t.Fatalf("超界页应返回空列表: %+v", p9)
	}
	// page_size 上限 200
	pBig, _ := s.Keys(ctx, Query{PageSize: 999})
	if pBig.PageSize != 200 {
		t.Fatalf("page_size 应被限制到 200，实际 %d", pBig.PageSize)
	}

	// 命名空间与关键字过滤
	pu, _ := s.Keys(ctx, Query{Namespace: "user"})
	if pu.Total != 2 || pu.List[0].Key != "user:1" {
		t.Fatalf("按命名空间过滤错误: %+v", pu)
	}
	pk, _ := s.Keys(ctx, Query{Keyword: "role"})
	if pk.Total != 1 || pk.List[0].Key != "role:1" {
		t.Fatalf("按关键字过滤错误: %+v", pk)
	}
}

func TestDeleteValidationAndResult(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()

	if _, err := s.Delete(ctx, nil); err == nil || !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("空键列表应返回参数错误，实际: %v", err)
	}
	if _, err := s.Delete(ctx, []string{"  ", ""}); err == nil || !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("全空白键应返回参数错误，实际: %v", err)
	}
	tooMany := make([]string, cache.DefaultScanLimit+1)
	for i := range tooMany {
		tooMany[i] = "k"
	}
	if _, err := s.Delete(ctx, tooMany); err == nil || !isCode(err, errs.CodeBadRequest) {
		t.Fatalf("超过单次上限应返回参数错误，实际: %v", err)
	}

	n, err := s.Delete(ctx, []string{" user:1 ", "", "not-exist"})
	if err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("应只删除 1 个存在的键，实际 %d", n)
	}
	left, _ := s.Keys(ctx, Query{})
	if left.Total != 3 {
		t.Fatalf("删除后应剩 3 个键，实际 %d", left.Total)
	}
}

func TestFlushValidationAndScope(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()

	for _, bad := range []string{"bad/ns", "含中文", strings.Repeat("a", 65)} {
		if _, err := s.Flush(ctx, bad); err == nil || !isCode(err, errs.CodeBadRequest) {
			t.Fatalf("非法命名空间 %q 应返回参数错误，实际: %v", bad, err)
		}
	}

	n, err := s.Flush(ctx, "user")
	if err != nil || n != 2 {
		t.Fatalf("清空 user 命名空间应删 2 个键，实际 n=%d err=%v", n, err)
	}
	left, _ := s.Keys(ctx, Query{})
	if left.Total != 2 {
		t.Fatalf("其它命名空间不应受影响，剩余 %d", left.Total)
	}
	n, err = s.Flush(ctx, "")
	if err != nil || n != 2 {
		t.Fatalf("清空全部应删剩余 2 个键，实际 n=%d err=%v", n, err)
	}
}

func TestHandlers(t *testing.T) {
	s, _ := newTestService(t)
	h := NewHandler(s)

	w, env := apitest.Call(t, h.Overview, http.MethodGet, "/cache/overview", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var ov Overview
	apitest.Decode(t, env, &ov)
	if ov.Kind != "local" || ov.Keys != 4 {
		t.Fatalf("概况响应错误: %+v", ov)
	}

	w, env = apitest.Call(t, h.Keys, http.MethodGet, "/cache/keys?page=1&page_size=2&namespace=user", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var pg Page
	apitest.Decode(t, env, &pg)
	if pg.Total != 2 || len(pg.List) != 2 {
		t.Fatalf("列表响应错误: %+v", pg)
	}

	// 删除：合法键成功；空列表走业务校验 400
	w, env = apitest.Call(t, h.Delete, http.MethodDelete, "/cache/keys", `{"keys":["user:1"]}`, nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var del struct {
		Deleted int64 `json:"deleted"`
	}
	apitest.Decode(t, env, &del)
	if del.Deleted != 1 {
		t.Fatalf("删除数量错误: %+v", del)
	}
	w, env = apitest.Call(t, h.Delete, http.MethodDelete, "/cache/keys", `{"keys":[]}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)
	if env.Code != errs.CodeBadRequest {
		t.Fatalf("业务码应为校验错误，实际 %d", env.Code)
	}

	// 清空必须显式确认
	w, env = apitest.Call(t, h.Flush, http.MethodPost, "/cache/flush", `{"namespace":"user"}`, nil)
	apitest.Expect(t, w, env, http.StatusBadRequest)
	w, env = apitest.Call(t, h.Flush, http.MethodPost, "/cache/flush", `{"namespace":"user","confirm":true}`, nil)
	apitest.Expect(t, w, env, http.StatusOK)
}
