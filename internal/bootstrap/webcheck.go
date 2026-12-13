package bootstrap

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.uber.org/zap"

	"github.com/MITEZ360/tenon/internal/platform/modulekit"
	"github.com/MITEZ360/tenon/web"
)

// verifyFrontend 校验嵌入的前端产物与本二进制编译进来的模块是否一致。
//
// 为什么需要它：前端页面由 VITE_MODULES 裁剪，后端路由由发行版的 import
// 清单决定，两者本该同源。但构建流程只要有一处走偏（共用 web/dist 被并发
// 覆盖、手工替换 dist、旧产物没清），二进制就会带着"页面在、接口 404"的
// 组合出厂，而且编译、单测、页面加载都不报错，只有用户点进去才发现。
//
// product 为空（测试、临时 go run）时不做校验：此时没有"这是哪个发行版"
// 的断言，拿一份全量 dist 也能正常跑。
func (b *boot) verifyFrontend() error {
	if b.product == "" {
		return nil
	}
	manifest, err := web.ReadManifest()
	if errors.Is(err, web.ErrManifestMissing) {
		// 开发期常直接用 pnpm dev / 旧 dist 跑，不阻断；生产必须带清单。
		if b.cfg.App.Env == "prod" {
			return fmt.Errorf("前端产物缺少 modules.json，无法校验发行版一致性（请用 make dist 构建）")
		}
		b.lg.Warn("前端产物缺少 modules.json，跳过一致性校验",
			zap.String("hint", "正式构建请使用 make dist-<产品>"))
		return nil
	}
	if err != nil {
		return err
	}
	if err := checkWebManifest(manifest, b.product, modulekit.Names()); err != nil {
		return err
	}
	b.lg.Info("前端产物与模块清单一致",
		zap.String("product", b.product),
		zap.Int("modules", len(manifest.Modules)))
	return nil
}

// checkWebManifest 是纯函数，便于单测覆盖全部失败分支。
//
// 规则：
//   - 清单带产品名时必须与二进制一致；空产品名表示全量构建，只校验模块集合；
//   - 模块集合必须与编译进二进制的模块完全相等，顺序无关；
//   - 空模块集合一律拒绝：那意味着前端是全量产物，而当前二进制不是。
func checkWebManifest(m web.Manifest, product string, compiled []string) error {
	if len(m.Modules) == 0 {
		return fmt.Errorf("前端模块清单为空：产物是按全量构建的，当前发行版 %s 只含编译期模块", product)
	}
	if m.Product != "" && m.Product != product {
		return fmt.Errorf("前端产物属于 %q，当前二进制是 %q（嵌入的前端与发行版不匹配）", m.Product, product)
	}
	want := append([]string(nil), compiled...)
	got := append([]string(nil), m.Modules...)
	sort.Strings(want)
	sort.Strings(got)
	if strings.Join(want, " ") != strings.Join(got, " ") {
		return fmt.Errorf("前端模块清单与编译期模块不一致：前端 [%s]，二进制 [%s]",
			strings.Join(got, " "), strings.Join(want, " "))
	}
	return nil
}
