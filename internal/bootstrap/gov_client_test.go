package bootstrap

import (
	"testing"

	"github.com/MITEZ360/tenon/internal/platform/config"
)

// 服务目录里的名字按运行形态推导：网关叫 tenon-gateway，单体与领域服务叫
// tenon-core。写死成 tenon-gateway 会让所有服务实例挤进网关的分组。
func TestGovServiceNameDefaults(t *testing.T) {
	cases := []struct {
		name       string
		mode       string
		configured string
		want       string
	}{
		{"网关留空取 tenon-gateway", "gateway", "", "tenon-gateway"},
		{"服务留空取 tenon-core", "service", "", "tenon-core"},
		{"单体留空取 tenon-core", "mono", "", "tenon-core"},
		{"显式配置优先", "gateway", "custom-gw", "custom-gw"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Micro.Mode = c.mode
			cfg.Gov.ServiceName = c.configured
			if got := govServiceName(cfg); got != c.want {
				t.Fatalf("govServiceName = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAnnounceOfService(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.Port = 9001
	cfg.Gov.Announce = true
	cfg.Gov.AdvertiseAddr = "127.0.0.1"
	cfg.Micro.Mode = "service"
	cfg.App.Version = "1.2.3"

	ann := announceOf(cfg)
	if ann == nil {
		t.Fatal("announce 应生成自注册参数")
	}
	if ann.Service != "tenon-core" || ann.InstanceID != "127.0.0.1:9001" ||
		ann.Host != "127.0.0.1" || ann.Port != 9001 || ann.Version != "1.2.3" {
		t.Fatalf("自注册参数异常: %+v", ann)
	}

	cfg.Gov.Announce = false
	if got := announceOf(cfg); got != nil {
		t.Fatalf("关闭 announce 后不应自注册: %+v", got)
	}
}
