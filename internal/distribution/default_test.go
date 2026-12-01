package distribution

import (
	"testing"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
)

// 默认发行版的边界要可断言：谁把可选业务模块加回 default.go，这条会红。
//
// 自助注册（cnauth）、会员充值（recharge）是真正的可选业务，只在
// make dist MODULES="... " 生成的 profile.go 里出现；默认构建里连代码都没有。
//
// 资讯（news）不在此列：它是默认版的一部分，只做内容的场景用
// make dist-content 裁掉会员、充值、工作流、集群，而不是裁掉资讯本身。
func TestDefaultDistributionExcludesOptional(t *testing.T) {
	for _, name := range []string{"cnauth", "recharge"} {
		if _, ok := modulekit.Find(name); ok {
			t.Fatalf("%s 不应出现在默认发行版；需要时用 make dist MODULES=\"user %s\" 组装", name, name)
		}
	}
}

// 通用后台能力必须默认就有，否则"开箱可用"的承诺不成立。
func TestDefaultDistributionKeepsCore(t *testing.T) {
	for _, name := range []string{
		"auth", "menu", "config", "dict", "notice", // 常驻
		"user", "role", "dept", "dashboard", // 后台管理
		"audit", "job", "file", "monitor", "configcenter", "cluster", // 运维
		"apikey", "news", // 内容资讯与它的开放接口鉴权
	} {
		if _, ok := modulekit.Find(name); !ok {
			t.Errorf("默认发行版缺少 %s", name)
		}
	}
}
