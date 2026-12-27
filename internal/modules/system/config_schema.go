package system

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/MITEZ360/tenon/internal/platform/uipref"
	"github.com/MITEZ360/tenon/pkg/errs"
)

// 参数值类型：前端据此渲染开关、数字输入、下拉选择等控件，后端用同一份规则校验。
const (
	ConfigTypeString = "string"
	ConfigTypeText   = "text"
	ConfigTypeInt    = "int"
	ConfigTypeFloat  = "float"
	ConfigTypeBool   = "bool"
	ConfigTypeSelect = "select"
	ConfigTypeTheme  = "theme"
	ConfigTypeJSON   = "json"
)

// BuiltinConfig 系统内置参数登记项。
// 内置参数由代码定义名称、键、分组、类型与默认值，管理端只能修改其值。
type BuiltinConfig struct {
	Key     string
	Default string
	Name    string
	Group   string
	Remark  string
	Type    string
	Options []string
	Public  bool
	Min     *int64
	Max     *int64
}

func i64(v int64) *int64 { return &v }

// builtinConfigs 是系统内置参数全集。启动时 EnsureBuiltins 会补齐缺失行并同步元数据，
// 保留已保存的参数值。新增内置项在这里追加即可。
var builtinConfigs = []BuiltinConfig{
	{Key: "site.name", Default: "Tenon 企业管理平台", Name: "站点名称", Group: "basic",
		Remark: "显示在浏览器标题、登录页与侧边栏", Type: ConfigTypeString, Public: true},
	{Key: "site.copyright", Default: "© 2026 Tenon Framework", Name: "版权信息", Group: "basic",
		Type: ConfigTypeString, Public: true},
	{Key: "security.password.min_len", Default: "8", Name: "密码最小长度", Group: "security",
		Type: ConfigTypeInt, Min: i64(6), Max: i64(64)},
	{Key: "security.login.max_fail", Default: "5", Name: "最大登录失败次数", Group: "security",
		Remark: "超过后锁定账号", Type: ConfigTypeInt, Min: i64(0), Max: i64(100)},
	{Key: "upload.max_size_mb", Default: "20", Name: "上传大小上限(MB)", Group: "storage",
		Type: ConfigTypeInt, Public: true, Min: i64(1), Max: i64(1024)},
	{Key: "mail.from_name", Default: "Tenon 通知", Name: "邮件发件人名称", Group: "mail",
		Type: ConfigTypeString},
	{Key: "ui.theme.default", Default: "", Name: "系统默认外观", Group: "ui",
		Remark: "管理员统一配置的界面外观，用户可在个人主题设置里覆盖", Type: ConfigTypeTheme, Public: true},
	{Key: "profile.avatar_editable", Default: "true", Name: "允许上传/更换头像", Group: "profile",
		Remark: "关闭后个人中心不能上传、更换或移除头像", Type: ConfigTypeBool},
	{Key: "profile.nickname_editable", Default: "true", Name: "允许修改昵称", Group: "profile",
		Remark: "关闭后个人中心不能修改昵称，管理员接口不受影响", Type: ConfigTypeBool},
	{Key: "profile.real_name_editable", Default: "true", Name: "允许修改姓名", Group: "profile",
		Remark: "关闭后个人中心不能修改姓名", Type: ConfigTypeBool},
	{Key: "profile.email_editable", Default: "true", Name: "允许修改邮箱", Group: "profile",
		Remark: "关闭后个人中心不能修改邮箱", Type: ConfigTypeBool},
	{Key: "profile.phone_editable", Default: "true", Name: "允许修改手机号", Group: "profile",
		Remark: "关闭后个人中心不能修改手机号", Type: ConfigTypeBool},
	{Key: "profile.gender_editable", Default: "true", Name: "允许修改性别", Group: "profile",
		Remark: "关闭后个人中心不能修改性别", Type: ConfigTypeBool},
}

var builtinConfigIndex = func() map[string]BuiltinConfig {
	m := make(map[string]BuiltinConfig, len(builtinConfigs))
	for _, b := range builtinConfigs {
		m[b.Key] = b
	}
	return m
}()

// NormalizeConfigType 归一化参数值类型；未知类型回退为 string。
func NormalizeConfigType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ConfigTypeString:
		return ConfigTypeString
	case ConfigTypeText, ConfigTypeInt, ConfigTypeFloat, ConfigTypeBool,
		ConfigTypeSelect, ConfigTypeTheme, ConfigTypeJSON:
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ConfigTypeString
	}
}

// ValidConfigType 判断是否支持该参数值类型。
func ValidConfigType(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ConfigTypeString, ConfigTypeText, ConfigTypeInt, ConfigTypeFloat,
		ConfigTypeBool, ConfigTypeSelect, ConfigTypeTheme, ConfigTypeJSON:
		return true
	default:
		return false
	}
}

// NormalizeOptions 去空白、去重，保持原顺序。
func NormalizeOptions(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, item := range in {
		v := strings.TrimSpace(item)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func encodeOptions(opts []string) string {
	if len(opts) == 0 {
		return ""
	}
	b, err := json.Marshal(opts)
	if err != nil {
		return ""
	}
	return string(b)
}

func decodeOptions(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err == nil {
		return out
	}
	// 兼容手工填写的逗号分隔值。
	parts := strings.Split(raw, ",")
	return NormalizeOptions(parts)
}

// ValidateConfigValue 按类型与候选项校验参数值，返回规范化后的值。
func ValidateConfigValue(typ string, options []string, value string, min, max *int64) (string, error) {
	typ = NormalizeConfigType(typ)
	switch typ {
	case ConfigTypeBool:
		v := strings.ToLower(strings.TrimSpace(value))
		if v != "true" && v != "false" {
			return "", errs.BadRequest("布尔参数值只能是 true 或 false")
		}
		return v, nil
	case ConfigTypeInt:
		n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return "", errs.BadRequest("参数值必须是整数")
		}
		if min != nil && n < *min {
			return "", errs.BadRequest(fmt.Sprintf("参数值不能小于 %d", *min))
		}
		if max != nil && n > *max {
			return "", errs.BadRequest(fmt.Sprintf("参数值不能大于 %d", *max))
		}
		return strconv.FormatInt(n, 10), nil
	case ConfigTypeFloat:
		f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return "", errs.BadRequest("参数值必须是数字")
		}
		return strconv.FormatFloat(f, 'g', -1, 64), nil
	case ConfigTypeSelect:
		v := strings.TrimSpace(value)
		if len(options) == 0 {
			return "", errs.BadRequest("下拉参数未配置候选项")
		}
		for _, o := range options {
			if v == o {
				return v, nil
			}
		}
		return "", errs.BadRequest("参数值必须是候选项之一")
	case ConfigTypeTheme:
		if strings.TrimSpace(value) == "" {
			return "", nil
		}
		normalized, err := uipref.NormalizeTheme(value)
		if err != nil {
			return "", errs.BadRequest(uipref.Message(err))
		}
		return normalized, nil
	case ConfigTypeJSON:
		if strings.TrimSpace(value) == "" {
			return "", nil
		}
		if !json.Valid([]byte(value)) {
			return "", errs.BadRequest("参数值必须是合法 JSON")
		}
		return value, nil
	case ConfigTypeText:
		return value, nil
	default:
		return value, nil
	}
}
