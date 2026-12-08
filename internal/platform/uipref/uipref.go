// Package uipref 界面外观偏好的规范化与存放约定。
//
// 外观有两层来源，服务端都要存，但优先级不同：
//
//	系统默认  sys_config(config_key = ui.theme.default, public = true)
//	个人偏好  sys_user.theme
//
// 个人为空表示「没自定义过」，此时跟随系统默认。两边存的是同一份 JSON，
// 所以规范化放在这里，由认证与系统参数两块共用——否则两处各写一套校验，
// 迟早出现「同一个对象存进去形状不一样」，前端解析时一半生效一半失效。
package uipref

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Key 系统默认外观在 sys_config 里的配置键。
//
// 带 public 标记，登录页通过 /api/v1/public/configs 就能拿到——
// 登录前还没有个人偏好，那时生效的就是系统默认。
const Key = "ui.theme.default"

// MaxLen 单份外观 JSON 的长度上限，与 sys_user.theme 列宽一致。
// 超长直接拒绝而不是截断：截断出来的半截 JSON 前端只能当非法值丢掉。
const MaxLen = 512

// Theme 是前端 `web/src/utils/theme.ts` 里 ThemePrefs 的服务端镜像。
//
// 只有白名单字段会落库：未知键在解码时被丢弃，旧版本前端、手改的 payload
// 都不会把已存的值搞脏。
type Theme struct {
	Color    string `json:"color"`    // 基色，空表示跟随环境色
	Menu     string `json:"menu"`     // 侧栏：light / dark / brand / custom
	MenuBg   string `json:"menuBg"`   // 侧栏自定义底色
	Header   string `json:"header"`   // 顶栏：同上
	HeaderBg string `json:"headerBg"` // 顶栏自定义底色
	Radius   string `json:"radius"`   // 圆角：compact / default / large
	Dark     bool   `json:"dark"`
	Grey     bool   `json:"grey"`
	Weak     bool   `json:"weak"`
}

var (
	hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	surfaces = []string{"light", "dark", "brand", "custom"}
	radii    = []string{"compact", "default", "large"}
)

// NormalizeTheme 把任意来源的外观 JSON 收敛成规范值。
//
// 非法颜色退回空串（等价于「跟随环境」），非法枚举退回默认档，
// 而不是整份拒绝——一个手滑写坏的圆角档位不该让整页掉回出厂配色。
func NormalizeTheme(raw string) (string, error) {
	if len(raw) > MaxLen {
		return "", errTooLong
	}
	var in Theme
	// 少一层缩进也算超长之外的形状错误：数组、字符串、数字都会在这里失败
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &in); err != nil {
		return "", errInvalid
	}
	out := Theme{
		Color:    pickColor(in.Color),
		Menu:     pickEnum(in.Menu, surfaces, "light"),
		MenuBg:   pickColorOrDefault(in.MenuBg, "#151a22"),
		Header:   pickEnum(in.Header, surfaces, "light"),
		HeaderBg: pickColorOrDefault(in.HeaderBg, "#151a22"),
		Radius:   pickEnum(in.Radius, radii, "default"),
		Dark:     in.Dark,
		Grey:     in.Grey,
		Weak:     in.Weak,
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ParseTheme 反解已存的规范值；给需要读单个字段的调用方用。
func ParseTheme(raw string) (Theme, bool) {
	var t Theme
	if json.Unmarshal([]byte(raw), &t) != nil {
		return Theme{}, false
	}
	return t, true
}

func pickColor(v string) string {
	if hexColor.MatchString(v) {
		return strings.ToLower(v)
	}
	return ""
}

func pickColorOrDefault(v, def string) string {
	if hexColor.MatchString(v) {
		return strings.ToLower(v)
	}
	return def
}

func pickEnum(v string, allowed []string, def string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return def
}

type normalizeError string

func (e normalizeError) Error() string { return string(e) }

// Message 把规范化错误转成可直接回给用户的中文提示。
func Message(err error) string {
	var e normalizeError
	if errors.As(err, &e) {
		return string(e)
	}
	return string(errInvalid)
}

const (
	errInvalid normalizeError = "主题偏好格式无效"
	errTooLong normalizeError = "主题偏好过长"
)
