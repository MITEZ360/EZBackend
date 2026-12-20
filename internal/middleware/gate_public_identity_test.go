package middleware

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/MITEZ360/tenon/internal/model"
	"github.com/MITEZ360/tenon/internal/platform/authn"
	"github.com/MITEZ360/tenon/internal/platform/authz"
	"github.com/MITEZ360/tenon/internal/platform/cache"
	"github.com/MITEZ360/tenon/internal/platform/config"
	"github.com/MITEZ360/tenon/internal/platform/routekit"
)

// TestGatePublicRouteAttachesIdentity 公开路由带有效用户令牌时必须写入身份：
// 匿名可读的接口（如资讯开放读）依赖可选登录态做权限增强，例如判断会员权益。
func TestGatePublicRouteAttachesIdentity(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "gate.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.UserRole{}); err != nil {
		t.Fatal(err)
	}
	u := &model.User{Username: "alice", Nickname: "Alice", Status: model.StatusEnabled, IsSuper: true}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	ch, err := cache.New(config.Redis{}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Close() })
	jwt := authn.NewManager(config.JWT{Secret: "unit-test-jwt-secret-key-32bytes!!", Issuer: "tenon-test", AccessTTL: time.Hour})
	tok, _, err := jwt.Issue(authn.Claims{UserID: u.ID, Username: u.Username})
	if err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	reg := routekit.NewRegistry()
	res := routekit.NewResolver(reg)
	e := gin.New()
	seen := ""
	routekit.NewRouter(e.Group("/api/v1", AuthGate(GateDeps{
		Resolver: res,
		Auth:     AuthDeps{JWT: jwt, Authz: authz.NewLoader(db, ch, zap.NewNop())},
	})), reg, routekit.GroupPublic, "demo").GET("/pub", routekit.Public("公开内容"), func(c *gin.Context) {
		if id := Identity(c); id != nil {
			seen = id.UserID
		}
		c.Status(http.StatusOK)
	})
	res.Rebuild()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/pub", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	if w.Code != http.StatusOK || seen != u.ID {
		t.Fatalf("公开路由应附加用户身份: status=%d seen=%q", w.Code, seen)
	}
}
