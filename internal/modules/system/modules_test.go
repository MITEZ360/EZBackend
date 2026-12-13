package system

import (
	"net/http"
	"testing"

	"github.com/MITEZ360/tenon/internal/apitest"
)

// TestModulesHandler 验证公开清单返回运行期启用的模块，且不受调用方后续改切片影响。
func TestModulesHandler(t *testing.T) {
	mods := []string{"auth", "config", "user"}
	h := NewModulesHandler(mods, "tenon-base")
	mods[0] = "tampered"

	w, env := apitest.Call(t, h.List, http.MethodGet, "/public/modules", "", nil)
	apitest.Expect(t, w, env, http.StatusOK)

	var got PublicModules
	apitest.Decode(t, env, &got)
	if got.Product != "tenon-base" {
		t.Fatalf("产品标识不符: %q", got.Product)
	}
	if len(got.Modules) != 3 || got.Modules[0] != "auth" {
		t.Fatalf("模块清单不符（或未复制入参）: %v", got.Modules)
	}
}
