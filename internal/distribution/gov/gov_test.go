package gov

import (
	"testing"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// TestGovDistributionModules 治理面必须带着集群协同（物理机多节点运维）
// 和服务治理模块，同时不带任何业务模块与静态路由清单。
func TestGovDistributionModules(t *testing.T) {
	for _, name := range []string{"cluster", "registry", "route", "govconfig", "configcenter", "auth", "user"} {
		if _, ok := modulekit.Find(name); !ok {
			t.Errorf("治理面发行版缺少 %s", name)
		}
	}
	for _, name := range []string{"routemanage", "news", "membership", "recharge", "cnauth", "flow"} {
		if _, ok := modulekit.Find(name); ok {
			t.Errorf("治理面发行版不应包含业务模块 %s", name)
		}
	}
}
