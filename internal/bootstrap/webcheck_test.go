package bootstrap

import (
	"strings"
	"testing"

	"github.com/MITEZ360/tenon/web"
)

// TestCheckWebManifest 逐条覆盖启动自检的判据。
//
// 这些分支不依赖数据库或前端产物，纯函数测得起；真正会让线上出问题的
// 恰恰是"清单不匹配"这种编译期看不出来的组合。
func TestCheckWebManifest(t *testing.T) {
	compiled := []string{"auth", "config", "user"}

	cases := []struct {
		name    string
		m       web.Manifest
		product string
		wantErr string
	}{
		{
			name:    "一致且顺序无关",
			m:       web.Manifest{Product: "tenon-base", Modules: []string{"user", "auth", "config"}},
			product: "tenon-base",
		},
		{
			name:    "全量产物按模块集合校验",
			m:       web.Manifest{Product: "", Modules: []string{"auth", "config", "user"}},
			product: "tenon",
		},
		{
			name:    "产品不匹配",
			m:       web.Manifest{Product: "tenon", Modules: compiled},
			product: "tenon-base",
			wantErr: "不匹配",
		},
		{
			name:    "模块多一个",
			m:       web.Manifest{Product: "tenon-base", Modules: []string{"auth", "config", "user", "news"}},
			product: "tenon-base",
			wantErr: "不一致",
		},
		{
			name:    "模块少一个",
			m:       web.Manifest{Product: "tenon-base", Modules: []string{"auth", "config"}},
			product: "tenon-base",
			wantErr: "不一致",
		},
		{
			name:    "空清单视为全量产物",
			m:       web.Manifest{Product: "", Modules: nil},
			product: "tenon-base",
			wantErr: "为空",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkWebManifest(tc.m, tc.product, compiled)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("期望通过，实际报错: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("期望错误包含 %q，实际: %v", tc.wantErr, err)
			}
		})
	}
}
