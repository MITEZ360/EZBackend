package routemanage

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
	"github.com/MITEZ360/tenon/pkg/query"
)

// policyRows 是一份覆盖三个路由组、两种方法、两种鉴权档位的样本。
func policyRows() []PolicyRow {
	return []PolicyRow{
		{Method: "GET", Path: "/api/v1/users", Group: "authed", Kind: "perm", Perm: "system:user:list", Module: "user"},
		{Method: "POST", Path: "/api/v1/users", Group: "authed", Kind: "perm", Perm: "system:user:create", Module: "user"},
		{Method: "GET", Path: "/api/v1/news", Group: "public", Kind: "public", Module: "news"},
		{Method: "POST", Path: "/api/v1/frontend/events", Group: "open", Kind: "public", Module: "monitor"},
	}
}

// TestFilterPolicies 三个精确筛选与关键词必须真的生效。
//
// 改之前这个接口收下前端的 page/keyword/method/group/kind 却全部忽略，返回整表，
// 前端的筛选与翻页都是空转。前端按统一约定发参数，后端就得按统一约定消费。
func TestFilterPolicies(t *testing.T) {
	rows := policyRows()

	cases := []struct {
		name string
		p    *query.Params
		want int
	}{
		{"无筛选", &query.Params{Filters: map[string]string{}}, 4},
		{"按方法", &query.Params{Filters: map[string]string{"method": "post"}}, 2},
		{"方法大小写不敏感", &query.Params{Filters: map[string]string{"method": "POST"}}, 2},
		{"按组", &query.Params{Filters: map[string]string{"group": "authed"}}, 2},
		{"按鉴权档位", &query.Params{Filters: map[string]string{"kind": "public"}}, 2},
		{"组合筛选", &query.Params{Filters: map[string]string{"method": "GET", "group": "authed"}}, 1},
		{"关键词命中路径", &query.Params{Keyword: "users", Filters: map[string]string{}}, 2},
		{"关键词命中权限点", &query.Params{Keyword: "user:create", Filters: map[string]string{}}, 1},
		{"关键词大小写不敏感", &query.Params{Keyword: "USERS", Filters: map[string]string{}}, 2},
		{"筛到空", &query.Params{Filters: map[string]string{"group": "nope"}}, 0},
	}
	for _, tc := range cases {
		if got := len(filterPolicies(rows, tc.p)); got != tc.want {
			t.Fatalf("%s: 期望 %d 条，实际 %d", tc.name, tc.want, got)
		}
	}
}

// TestSlicePage 越界必须返回空切片而不是 nil：
// nil 序列化成 JSON 是 null，前端 `res.list ?? []` 能兜住，但第三方按数组解析会炸。
func TestSlicePage(t *testing.T) {
	rows := policyRows()

	if got := slicePage(rows, 1, 2); len(got) != 2 {
		t.Fatalf("第 1 页应有 2 条，实际 %d", len(got))
	}
	if got := slicePage(rows, 2, 2); len(got) != 2 || got[0].Method != "GET" || got[0].Path != "/api/v1/news" {
		t.Fatalf("第 2 页内容不符: %+v", got)
	}
	if got := slicePage(rows, 3, 2); len(got) != 0 || got == nil {
		t.Fatalf("越界页码应返回空切片，实际 %v（nil=%v）", got, got == nil)
	}
	if got := slicePage(rows, 1, 0); len(got) != 0 || got == nil {
		t.Fatal("页大小为 0 时应返回空切片")
	}
}

// TestPolicyRowCarriesGroup 策略行必须带路由组。
//
// 不带这个字段，前端的组分筛选是空转：它把 group 传给后端，后端没有可比的值，
// 只能忽略。这是「前端按约定发、后端不按约定消费」的典型症状。
func TestPolicyRowCarriesGroup(t *testing.T) {
	reg := routekit.NewRegistry()
	g := gin.New().Group("/api/v1")
	routekit.NewRouter(g, reg, routekit.GroupAuthed, "user").
		GET("/users", routekit.Perm("system:user:list"), func(*gin.Context) {})

	res := routekit.NewResolver(reg)
	res.Rebuild()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.RoutePolicy{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}

	svc := NewPolicyService(db, zap.NewNop())
	svc.Bind(res)
	rows := svc.List()
	if len(rows) != 1 {
		t.Fatalf("应返回 1 条，实际 %d", len(rows))
	}
	if rows[0].Group != routekit.GroupAuthed {
		t.Fatalf("策略行应带路由组，实际 %q", rows[0].Group)
	}
}
