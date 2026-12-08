package uipref

import "testing"

// TestNormalizeTheme 固化外观偏好的收敛规则：只留白名单字段、
// 非法值就地退回默认档而不是整份拒绝。
func TestNormalizeTheme(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{
			name: "完整对象",
			raw:  `{"color":"#CA8A04","menu":"brand","header":"dark","radius":"large","dark":true}`,
			// 键序按结构体固定，颜色统一小写
			want: `{"color":"#ca8a04","menu":"brand","menuBg":"#151a22","header":"dark","headerBg":"#151a22","radius":"large","dark":true,"grey":false,"weak":false}`,
		},
		{
			name: "未知字段丢弃",
			raw:  `{"dark":true,"futureOption":"x"}`,
			want: `{"color":"","menu":"light","menuBg":"#151a22","header":"light","headerBg":"#151a22","radius":"default","dark":true,"grey":false,"weak":false}`,
		},
		{
			name: "空对象等于全默认",
			raw:  `{}`,
			want: `{"color":"","menu":"light","menuBg":"#151a22","header":"light","headerBg":"#151a22","radius":"default","dark":false,"grey":false,"weak":false}`,
		},
		{
			name: "非法枚举与颜色退回默认",
			raw:  `{"color":"red","menu":"glass","radius":"huge","menuBg":"#fff"}`,
			want: `{"color":"","menu":"light","menuBg":"#151a22","header":"light","headerBg":"#151a22","radius":"default","dark":false,"grey":false,"weak":false}`,
		},
		{name: "空字符串", raw: ``, wantErr: true},
		{name: "数组不是对象", raw: `[1,2]`, wantErr: true},
		{name: "裸标量", raw: `"dark"`, wantErr: true},
		{name: "非法 JSON", raw: `{"color":`, wantErr: true},
		{name: "超长", raw: `{"color":"` + longStr(MaxLen) + `"}`, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NormalizeTheme(c.raw)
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
				t.Fatalf("NormalizeTheme =\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

func TestParseTheme(t *testing.T) {
	raw, err := NormalizeTheme(`{"color":"#0f766e","menu":"dark"}`)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ParseTheme(raw)
	if !ok || got.Color != "#0f766e" || got.Menu != "dark" {
		t.Fatalf("ParseTheme = %+v, ok=%v", got, ok)
	}
	if _, ok := ParseTheme("{oops"); ok {
		t.Fatal("坏 JSON 应当解析失败")
	}
}

func longStr(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
