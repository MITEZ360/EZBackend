// Package utils 汇集无业务耦合的通用工具函数。
package utils

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/MITEZ360/tenon/pkg/errs"
)

// ClientIP 返回客户端 IP。代理头只由 Gin 按 SetTrustedProxies 的可信列表解析；
// 直接取 X-Forwarded-For 最左值会让外部请求伪造 IP，绕过白名单和限流。
// trustProxy 参数保留以兼容调用方，实际信任范围由服务端配置决定。
func ClientIP(c *gin.Context, _ bool) string {
	if ip := c.ClientIP(); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		return c.Request.RemoteAddr
	}
	return host
}

// ClientKey 返回限流用的来源标识。
//
// IPv4 用单地址；IPv6 聚合到 /64 前缀——一个用户通常控制整个 /64，
// 里面有 2^64 个地址，按单地址限流等于没限（换一个地址就是新额度）。
// 这是 Cloudflare 等边缘服务的通行做法。
//
// 与 ClientIP 分开：日志与审计要看到真实地址，限流要用聚合后的网络标识，
// 混用会让日志里出现被截断的地址。
func ClientKey(c *gin.Context, trustProxy bool) string {
	ip := ClientIP(c, trustProxy)
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ip
	}
	if parsed.To4() != nil {
		return ip
	}
	return parsed.Mask(net.CIDRMask(64, 128)).String()
}

// BuildTree 将扁平列表组装为树，适用于菜单、部门等层级数据。
// parentOf 返回空字符串或根标记表示顶层。
func BuildTree[T any](items []T, id func(T) string, parentOf func(T) string, setChildren func(T, []T), isRoot func(string) bool) []T {
	children := make(map[string][]T, len(items))
	roots := make([]T, 0, len(items))
	for _, it := range items {
		pid := parentOf(it)
		if pid == "" || isRoot(pid) {
			roots = append(roots, it)
			continue
		}
		children[pid] = append(children[pid], it)
	}
	var attach func(nodes []T)
	attach = func(nodes []T) {
		for i := range nodes {
			kids := children[id(nodes[i])]
			if len(kids) > 0 {
				attach(kids)
				setChildren(nodes[i], kids)
			}
		}
	}
	attach(roots)
	return roots
}

// DefaultIsRoot 判断父级标识是否表示根节点。
func DefaultIsRoot(pid string) bool { return pid == "" || pid == "0" }

// MaskedPlaceholder 是管理端读回敏感字段时的占位符。
//
// 之前这个字面量分散在 system / recharge / govconfig 三处各写一遍。分散的后果
// 不是"不好看"，而是保存时的比对可能失配：一边写 "******"、另一边写 "****** "
// （多一个空格），占位符就会被当成真实值写进数据库，把用户的密钥覆盖掉。
const MaskedPlaceholder = "******"

// MaskIfSet 非空时返回占位符，空值原样返回。
//
// 空值必须保持空：前端用空值判断"未配置"，统一换成占位符会让用户以为已经配过。
func MaskIfSet(v string) string {
	if v == "" {
		return ""
	}
	return MaskedPlaceholder
}

// MaskPhone 手机号脱敏：138****8000。
func MaskPhone(phone string) string {
	if len(phone) < 7 {
		return strings.Repeat("*", len(phone))
	}
	return phone[:3] + "****" + phone[len(phone)-4:]
}

// MaskEmail 邮箱脱敏：ab***@example.com。
func MaskEmail(email string) string {
	at := strings.IndexByte(email, '@')
	if at <= 1 {
		return "***"
	}
	name := email[:at]
	if len(name) <= 2 {
		return name[:1] + "***" + email[at:]
	}
	return name[:2] + "***" + email[at:]
}

// MaskSecret 保留首尾各 4 位，用于 API Key 展示。
func MaskSecret(s string) string {
	if len(s) <= 8 {
		return strings.Repeat("*", len(s))
	}
	return s[:4] + "****" + s[len(s)-4:]
}

const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// RandomString 生成 n 位密码学安全随机字符串。
func RandomString(n int) string {
	if n <= 0 {
		n = 16
	}
	b := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range b {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			b[i] = 'x'
			continue
		}
		b[i] = alphabet[v.Int64()]
	}
	return string(b)
}

// RandomToken 生成 n 字节熵的 URL 安全随机令牌。
func RandomToken(n int) string {
	if n <= 0 {
		n = 32
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return RandomString(n * 2)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// RandomHex 生成 n 字节熵的小写十六进制随机串（长度 2n）。签名 nonce 之类
// 只要求"每次都不同且不可预测"的字段用它，不要各自再写一份 rand.Read + hex。
func RandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// FormatBytes 将字节数转为可读形式。
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	div, exp := int64(unit), 0
	for n/div >= unit && exp < 4 {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	return strconv.FormatFloat(v, 'f', 1, 64) + string("KMGTP"[exp]) + "B"
}

// TruncateRunes 按字符数静默截断，不加省略号。
//
// 与 Truncate 分开：写进日志字段、指标标签、数据库列的值不能带 "..."，
// 那会污染内容（前端展示截断才需要提示"还有更多"）。按 rune 截断，
// 不会切出半个汉字。
func TruncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// Truncate 按字符数截断字符串，超长时追加省略号，用于展示文案。
func Truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return TruncateRunes(s, max) + "..."
}

// SafeFilename 清理文件名，防止路径穿越。
func SafeFilename(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.ReplaceAll(name, "..", "")
	repl := strings.NewReplacer("/", "_", "\\", "_", "\x00", "")
	name = repl.Replace(name)
	if name == "" || name == "." {
		return "file"
	}
	return name
}

// TodayRange 返回今日 00:00:00 与明日 00:00:00（本地时区）。
func TodayRange(now time.Time) (time.Time, time.Time) {
	loc := now.Location()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

// DaysAgo 返回 n 天前的零点。
func DaysAgo(now time.Time, n int) time.Time {
	loc := now.Location()
	d := now.AddDate(0, 0, -n)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
}

// UniqueStrings 去重并保持顺序。
func UniqueStrings(list []string) []string {
	seen := make(map[string]struct{}, len(list))
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// Int8Or 返回指针指向的值，nil 时返回默认值。
// 用于区分"未提供"与"显式传 0"——后者在状态、排序等字段上有实际含义。
func Int8Or(p *int8, def int8) int8 {
	if p == nil {
		return def
	}
	return *p
}

// OrDefault 返回去掉首尾空白后非空的字符串，否则返回默认值。
func OrDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// OrDefaultInt 返回正数原值，否则返回默认值。
func OrDefaultInt(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}

// ParseStringMap 解析 JSON 对象形式的字符串映射（标签、请求头、query 等）。
// 空串、"{}" 与非法 JSON 一律返回 nil：这些字段在库里是文本列，历史数据可能
// 为空，调用方按"没有附加项"处理即可，不必逐处判空。
func ParseStringMap(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil || len(m) == 0 {
		return nil
	}
	return m
}

// ValidateIdent 校验标识类字段（服务名、命名空间等）：非空、长度受限、
// 只允许字母数字与 . _ -，且以字母或数字开头。
//
// 这些标识会拼进缓存键、发布域与转发目标，放行空白或斜杠会让"按名字查找"
// 变得不可靠。
func ValidateIdent(label, v string, maxLen int) error {
	if v == "" {
		return errs.Validation(label + "不能为空")
	}
	if len(v) > maxLen {
		return errs.Validation(fmt.Sprintf("%s过长（上限 %d 字符）", label, maxLen))
	}
	if !identRe.MatchString(v) {
		return errs.Validation(label + "只能包含字母、数字、中划线、下划线与点，且需以字母或数字开头")
	}
	return nil
}

// identRe 是标识类字段的统一格式：首字符字母或数字，其余允许 . _ -。
var identRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
