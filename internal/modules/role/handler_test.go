package role

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/apitest"
)

// 处理器只做「绑定 + 调服务 + 序列化」，但这一层恰恰是接口契约所在：
// 少一个 c.Param、状态码写错、绑定时漏了校验，前端就只能看到 200 + 空数据。
// 这里用 gin 的测试上下文直接调用，不起监听、不连网络（装置见 internal/apitest）。

func TestHandlerListReturnsPage(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)
	if _, err := svc.Create(context.Background(), &Input{Code: "ops", Name: "运维", DataScope: 4}); err != nil {
		t.Fatal(err)
	}

	w, env := apitest.Call(t, h.List, http.MethodGet, "/roles?page=1&page_size=10", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	if env.Code != 0 {
		t.Fatalf("业务码应为 0，实际 %d", env.Code)
	}
	var page struct {
		List  []map[string]any `json:"list"`
		Total int64            `json:"total"`
	}
	apitest.Decode(t, env, &page)
	if page.Total != 1 || len(page.List) != 1 {
		t.Fatalf("分页内容不对: total=%d len=%d", page.Total, len(page.List))
	}
	if page.List[0]["code"] != "ops" {
		t.Fatalf("字段名与前端约定不符: %v", page.List[0])
	}
}

func TestHandlerAll(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)

	w, env := apitest.Call(t, h.All, http.MethodGet, "/options/roles", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var list []map[string]any
	apitest.Decode(t, env, &list)
	if len(list) != 0 {
		t.Fatalf("空库应返回空数组，实际 %v", list)
	}
}

func TestHandlerCreateAndDuplicate(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)
	body := `{"code":"ops","name":"运维","dataScope":4}`

	w, env := apitest.Call(t, h.Create, http.MethodPost, "/roles", body, nil)
	apitest.Expect(t, w, env, http.StatusOK)
	var created struct {
		ID string `json:"id"`
	}
	apitest.Decode(t, env, &created)
	if created.ID == "" {
		t.Fatal("创建响应应回填 id")
	}

	w, env = apitest.Call(t, h.Create, http.MethodPost, "/roles", body, nil)
	apitest.Expect(t, w, env, http.StatusConflict)
	if env.Code == 0 {
		t.Fatal("冲突响应的业务码不该是 0")
	}
}

func TestHandlerCreateRejectsBadBody(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)

	// 缺必填 code：绑定阶段就该拦下，不能落到服务层
	w, _ := apitest.Call(t, h.Create, http.MethodPost, "/roles", `{"name":"没有编码"}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("缺必填字段应 400，实际 %d %s", w.Code, w.Body.String())
	}

	// dataScope 只允许 1-4
	w, _ = apitest.Call(t, h.Create, http.MethodPost, "/roles", `{"code":"x","name":"x","dataScope":9}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("枚举越界应 400，实际 %d", w.Code)
	}
}

func TestHandlerGetAndUpdateAndDelete(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)
	r, err := svc.Create(context.Background(), &Input{Code: "ops", Name: "运维", DataScope: 4})
	if err != nil {
		t.Fatal(err)
	}
	params := apitest.Path(r.ID)

	w, env := apitest.Call(t, h.Get, http.MethodGet, "/roles/"+r.ID, "", params)
	apitest.Expect(t, w, env, http.StatusOK)

	w, env = apitest.Call(t, h.Update, http.MethodPut, "/roles/"+r.ID,
		`{"code":"ops","name":"运维二组","dataScope":2}`, params)
	apitest.Expect(t, w, env, http.StatusOK)
	got, _ := svc.Get(context.Background(), r.ID)
	if got.Name != "运维二组" || got.DataScope != 2 {
		t.Fatalf("更新未生效: %+v", got)
	}

	w, env = apitest.Call(t, h.Delete, http.MethodDelete, "/roles/"+r.ID, "", params)
	apitest.Expect(t, w, env, http.StatusOK)
}

func TestHandlerNotFoundPaths(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)
	missing := apitest.Path("nope")

	for _, tc := range []struct {
		name   string
		method string
		body   string
		call   gin.HandlerFunc
	}{
		{"detail", http.MethodGet, "", h.Get},
		{"update", http.MethodPut, `{"code":"x","name":"x","dataScope":4}`, h.Update},
		{"delete", http.MethodDelete, "", h.Delete},
	} {
		w, env := apitest.Call(t, tc.call, tc.method, "/roles/nope", tc.body, missing)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s 不存在时应 404，实际 %d %s", tc.name, w.Code, w.Body.String())
		}
		if env.Code == 0 {
			t.Fatalf("%s 的业务码不该是 0", tc.name)
		}
	}
}

func TestHandlerMenuAssignment(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)
	r, err := svc.Create(context.Background(), &Input{Code: "ops", Name: "运维", DataScope: 4})
	if err != nil {
		t.Fatal(err)
	}
	params := apitest.Path(r.ID)

	w, env := apitest.Call(t, h.SetMenus, http.MethodPut, "/roles/"+r.ID+"/menus",
		`{"menuIds":["m1","m2"]}`, params)
	apitest.Expect(t, w, env, http.StatusOK)

	w, env = apitest.Call(t, h.Menus, http.MethodGet, "/roles/"+r.ID+"/menus", "", params)
	apitest.Expect(t, w, env, http.StatusOK)
	var ids []string
	if err := json.Unmarshal(env.Data, &ids); err != nil {
		t.Fatalf("应返回字符串数组: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("应有 2 条授权，实际 %v", ids)
	}
}

func TestHandlerSetMenusBadBody(t *testing.T) {
	svc, _ := newTestService(t)
	h := NewHandler(svc)
	r, _ := svc.Create(context.Background(), &Input{Code: "ops", Name: "运维", DataScope: 4})

	w, _ := apitest.Call(t, h.SetMenus, http.MethodPut, "/roles/x/menus", `{"menuIds":"不是数组"}`,
		apitest.Path(r.ID))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("类型不符应 400，实际 %d %s", w.Code, w.Body.String())
	}
}
