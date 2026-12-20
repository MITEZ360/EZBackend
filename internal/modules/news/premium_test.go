package news

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/config"
)

type fakeBenefits map[string]bool

func (f fakeBenefits) HasBenefit(_ context.Context, userID, key string) (bool, error) {
	return f[userID] && key == BenefitKeyPremium, nil
}

func enablePremium(svc *Service, freeWindowDays int) *config.Config {
	cfg := &config.Config{}
	cfg.News.Premium = true
	cfg.News.FreeWindowDays = freeWindowDays
	svc.SetConfig(cfg)
	return cfg
}

func TestCanReadPremium(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	member := &authn.Identity{UserID: "u-member"}

	// 未开启开关时任何调用方都放行。
	cfg := &config.Config{}
	svc.SetConfig(cfg)
	if ok, err := svc.CanReadPremium(ctx, nil); err != nil || !ok {
		t.Fatalf("未开启高级内容控制时应放行: ok=%v err=%v", ok, err)
	}

	enablePremium(svc, 0)
	if ok, _ := svc.CanReadPremium(ctx, nil); ok {
		t.Fatal("开启后匿名调用方不应读取高级内容")
	}
	if ok, _ := svc.CanReadPremium(ctx, member); ok {
		t.Fatal("未装配会员模块时任何用户都不应读取高级内容")
	}
	if ok, _ := svc.CanReadPremium(ctx, &authn.Identity{UserID: "ak:1", Kind: authn.KindService}); !ok {
		t.Fatal("机器身份（API 密钥）应放行")
	}
	svc.SetBenefitChecker(fakeBenefits{"u-member": true})
	if ok, err := svc.CanReadPremium(ctx, member); err != nil || !ok {
		t.Fatalf("会员应可读取高级内容: ok=%v err=%v", ok, err)
	}
	if ok, _ := svc.CanReadPremium(ctx, &authn.Identity{UserID: "u-free"}); ok {
		t.Fatal("非会员不应读取高级内容")
	}
}

func TestIngestPremiumFlagAndUpdate(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	it := extItem("p-1", "会员专享")
	it.Premium = true
	res, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}})
	if err != nil || res.Accepted != 1 {
		t.Fatalf("推送失败: res=%+v err=%v", res, err)
	}
	var a model.NewsArticle
	if err := db.Where("external_id = ?", "p-1").First(&a).Error; err != nil || !a.Premium {
		t.Fatalf("premium 标记未落库: %+v err=%v", a, err)
	}
	// 内容不变、仅 premium 标记变化也算一次更新，否则消费端永远拿不到新状态。
	it.Premium = false
	res, err = svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{it}})
	if err != nil || res.Updated != 1 {
		t.Fatalf("仅 premium 变化应计更新: res=%+v err=%v", res, err)
	}
	flag := true
	if _, err := svc.Update(ctx, a.ID, UpdateInput{Premium: &flag}); err != nil {
		t.Fatalf("编辑 premium 失败: %v", err)
	}
	if err := db.Where("id = ?", a.ID).First(&a).Error; err != nil || !a.Premium {
		t.Fatalf("编辑后 premium 应为 true: %+v err=%v", a, err)
	}
}

func premiumTestServer(t *testing.T, svc *Service) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewOpenHandler(svc)
	r.Use(func(c *gin.Context) {
		if id := c.GetHeader("X-Test-User"); id != "" {
			c.Set("identity", &authn.Identity{UserID: id})
		}
		c.Next()
	})
	r.GET("/news/:id", h.Detail)
	r.GET("/news", h.List)
	return r
}

func TestOpenDetailPremiumGate(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	now := time.Now()
	premium := extItem("pre-1", "高级内容")
	premium.Premium = true
	premium.PublishedAt = &now
	free := extItem("free-1", "基础内容")
	free.PublishedAt = &now
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{premium, free}}); err != nil {
		t.Fatalf("推送失败: %v", err)
	}
	var got model.NewsArticle
	if err := db.Where("external_id = ?", "pre-1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	enablePremium(svc, 0)
	svc.SetBenefitChecker(fakeBenefits{"u-member": true})
	r := premiumTestServer(t, svc)

	cases := []struct {
		name string
		url  string
		user string
		want int
	}{
		{"基础内容匿名可读", "/news/free-1", "", http.StatusOK},
		{"高级内容匿名拒绝", "/news/pre-1", "", http.StatusForbidden},
		{"高级内容非会员拒绝", "/news/pre-1", "u-free", http.StatusForbidden},
		{"高级内容会员可读", "/news/pre-1", "u-member", http.StatusOK},
	}
	// 取 free 条目的真实 ID
	var freeRow model.NewsArticle
	if err := db.Where("external_id = ?", "free-1").First(&freeRow).Error; err != nil {
		t.Fatal(err)
	}
	for i := range cases {
		if cases[i].url == "/news/free-1" {
			cases[i].url = "/news/" + freeRow.ID
		} else {
			cases[i].url = "/news/" + got.ID
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.url, nil)
			if c.user != "" {
				req.Header.Set("X-Test-User", c.user)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != c.want {
				t.Fatalf("status=%d want=%d body=%s", w.Code, c.want, w.Body.String())
			}
		})
	}
}

func TestOpenListFreeWindowAndMeta(t *testing.T) {
	svc, db := newTestService(t)
	seedSource(t, svc, "wire")
	ctx := context.Background()
	now := time.Now().UTC()
	recent := item("今天的消息", now.Add(-1*time.Hour))
	old := item("五天前的消息", now.Add(-5*24*time.Hour))
	if _, err := svc.Ingest(ctx, &IngestRequest{Source: "wire", Items: []IngestItem{recent, old}}); err != nil {
		t.Fatalf("推送失败: %v", err)
	}
	enablePremium(svc, 3)
	svc.SetBenefitChecker(fakeBenefits{"u-member": true})
	r := premiumTestServer(t, svc)

	list := func(user string) []string {
		req := httptest.NewRequest(http.MethodGet, "/news", nil)
		if user != "" {
			req.Header.Set("X-Test-User", user)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			Data struct {
				List []model.NewsArticle `json:"list"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("解析响应失败: %v", err)
		}
		out := make([]string, 0, len(resp.Data.List))
		for _, a := range resp.Data.List {
			out = append(out, a.Title)
		}
		return out
	}
	if got := list(""); len(got) != 1 || got[0] != "今天的消息" {
		t.Fatalf("非会员应只看到最近 3 天，实际 %v", got)
	}
	if got := list("u-free"); len(got) != 1 {
		t.Fatalf("非会员登录用户同样受历史窗口限制，实际 %v", got)
	}
	if got := list("u-member"); len(got) != 2 {
		t.Fatalf("会员应看到完整窗口，实际 %v", got)
	}
	// meta 下发高级内容开关与非会员窗口，端侧据此展示锁标识。
	meta, err := svc.BuildMeta(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !meta.Premium || meta.FreeWindowDays != 3 {
		t.Fatalf("meta 未反映高级内容配置: %+v", meta)
	}
	_ = db
}
