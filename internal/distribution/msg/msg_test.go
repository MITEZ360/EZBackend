package msg

import (
	"testing"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// TestMsgDistributionModules 消息管理发行版必须带齐注册、会员、充值、
// 资讯与开放密钥，同时不带工作流、集群协同与服务治理三件套。
func TestMsgDistributionModules(t *testing.T) {
	for _, name := range []string{
		"auth", "user", "role", "menu",
		"apikey", "news", "cnauth", "membership", "recharge",
		"message", "configcenter", "configclient", "routemanage",
	} {
		if _, ok := modulekit.Find(name); !ok {
			t.Errorf("消息管理发行版缺少 %s", name)
		}
	}
	for _, name := range []string{"flow", "cluster", "govconfig", "registry", "route"} {
		if _, ok := modulekit.Find(name); ok {
			t.Errorf("消息管理发行版不应包含 %s", name)
		}
	}
}
