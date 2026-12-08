package auth

import "testing"

// TestNormalizeTheme 主题偏好是前端定义的自由 JSON，后端只保证
// 「能解析成对象、不超长」。这里固化三条边界：合法对象规范化、
// 非对象/空对象拒绝、数组与裸标量拒绝（避免把任意字符串存进用户表）。
func TestNormalizeTheme(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{
			name: "合法对象按键排序",
			raw:  `{"menu":"dark","color":"#4f46e5"}`,
			// json.Marshal 对 map 按键排序，键序稳定才能直接比较与排查
			want: `{"color":"#4f46e5","menu":"dark"}`,
		},
		{
			name: "未知键保留",
			// 前端加了新开关而服务端没升级时，旧服务端也不该丢掉它
			raw:  `{"dark":true,"futureOption":"x"}`,
			want: `{"dark":true,"futureOption":"x"}`,
		},
		{name: "空对象", raw: `{}`, wantErr: true},
		{name: "空字符串", raw: ``, wantErr: true},
		{name: "数组不是对象", raw: `[1,2]`, wantErr: true},
		{name: "裸标量", raw: `"dark"`, wantErr: true},
		{name: "非法 JSON", raw: `{"color":`, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := normalizeTheme(c.raw)
			if c.wantErr {
				if err == nil {
					t.Fatalf("期望报错，实际得到 %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("不应报错: %v", err)
			}
			if got != c.want {
				t.Fatalf("normalizeTheme = %q, want %q", got, c.want)
			}
		})
	}
}
