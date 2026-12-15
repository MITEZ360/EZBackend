package logger

import (
	"regexp"
	"strings"

	"go.uber.org/zap/zapcore"
)

// redacted 是掩码后的替换值。
//
// 不用空串：空串与「字段本来就没有值」无法区分，采集端做过滤时会误判。
// 不保留尾号：部分掩码（`138****8000`）仍然泄漏可枚举的信息，而且每种字段
// 都要维护一套长度规则，收益抵不上复杂度。
const redacted = "[REDACTED]"

// queryTextKey 是语义约定里 SQL 文本的字段名，单独做字面量归一化。
const queryTextKey = "db.query.text"

// queryTextMaxLen 限制单条 SQL 的长度。参数化后的语句通常不超过 1KB，
// 超长多半是 IN 列表或误把整段 JSON 拼进语句，不截断会用一条日志撑爆磁盘配额。
const queryTextMaxLen = 4096

// sensitiveWords 是敏感键名。判定方式是「归一化后等于该词，或以该词结尾」：
//   - `password` / `user_password` / `newPassword` 都能命中；
//   - `token_count`、`email_verified` 不命中（不以敏感词结尾），避免误伤指标类字段。
//
// 组合词必须显式列出：`phone_number` 归一化后是 `phonenumber`，并不以 `phone`
// 结尾，靠后缀推断不出来。
var sensitiveWords = []string{
	"password", "passwd", "passphrase", "pwd",
	"secret", "clientsecret", "secretkey", "secretaccesskey",
	"token", "accesstoken", "refreshtoken", "idtoken", "csrftoken",
	"apikey", "accesskey", "privatekey",
	"credential", "credentials",
	"authorization", "cookie", "setcookie", "sessionid", "session",
	"idcard", "idnumber", "bankcard", "cardno", "cvv",
	"phone", "phonenumber", "mobile", "mobilephone",
	"email", "emailaddress",
}

// redactCore 在写出前把敏感字段替换成掩码。
//
// 放在进程内而不是交给采集端：采集端的脱敏规则要按每套部署单独配置，
// 属于「接入时需要额外适配」的成本；而日志一旦被采集走就收不回来，
// 应用侧漏一条，后面所有环节都补救不了。
type redactCore struct{ zapcore.Core }

// Check 必须把 redactCore 自己登记为写入目标。
//
// 只嵌入 zapcore.Core 时，Check 会提升到内层实现，CheckedEntry 里记的是内层
// core，Write 直接绕过这一层——字段于是明文写出，且没有任何报错。
func (c redactCore) Check(e zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Core.Enabled(e.Level) {
		return ce.AddCore(e, c)
	}
	return ce
}

func (c redactCore) With(fields []zapcore.Field) zapcore.Core {
	return redactCore{c.Core.With(redactFields(fields))}
}

func (c redactCore) Write(e zapcore.Entry, fields []zapcore.Field) error {
	return c.Core.Write(e, redactFields(fields))
}

// redactFields 返回处理后的副本，不改调用方传进来的 slice：
// 同一组 fields 可能被多个 core 复用，原地修改会串台。
func redactFields(fields []zapcore.Field) []zapcore.Field {
	if len(fields) == 0 {
		return fields
	}
	out := make([]zapcore.Field, len(fields))
	copy(out, fields)
	for i := range out {
		switch {
		case isSensitiveKey(out[i].Key):
			out[i] = zapcore.Field{Key: out[i].Key, Type: zapcore.StringType, String: redacted}
		case out[i].Key == queryTextKey:
			if s, ok := fieldString(out[i]); ok {
				out[i] = zapcore.Field{Key: out[i].Key, Type: zapcore.StringType, String: normalizeQuery(s, true)}
			}
		}
	}
	return out
}

// fieldString 取出字段的字符串值；非字符串类型返回 false，保持原样。
func fieldString(f zapcore.Field) (string, bool) {
	switch f.Type {
	case zapcore.StringType:
		return f.String, true
	case zapcore.ByteStringType:
		if b, ok := f.Interface.([]byte); ok {
			return string(b), true
		}
	case zapcore.ReflectType:
		if s, ok := f.Interface.(string); ok {
			return s, true
		}
	}
	return "", false
}

// isSensitiveKey 判定键名是否属于敏感字段。
func isSensitiveKey(key string) bool {
	if key == "" {
		return false
	}
	normalized := normalizeKey(key)
	for _, w := range sensitiveWords {
		if strings.HasSuffix(normalized, w) {
			return true
		}
	}
	return false
}

// normalizeKey 去掉分隔符并转小写，让 `api_key`、`apiKey`、`API-KEY` 归一到
// 同一个形式。分隔符本身不携带语义，保留它只会让每条规则都要写三遍。
func normalizeKey(key string) string {
	var b strings.Builder
	b.Grow(len(key))
	for _, r := range strings.ToLower(key) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sqlLiteral 匹配单引号字符串字面量，含转义的单引号（`”`）与反斜杠转义。
// 只处理 SQL 通用的这两种写法，不区分方言。
var sqlLiteral = regexp.MustCompile(`'(?:[^'\\]|\\.|'')*'`)

// sqlDoubleQuoted 匹配双引号包裹的内容。
//
// 含义随方言而变：mysql / sqlite 下 GORM 的 Explain 用双引号包**值**，
// postgres 下双引号是**标识符**（表名、列名）。所以只有前两者才替换它，
// 否则 PG 的语句会变成 `SELECT FROM ?` 之类，排查价值归零。
var sqlDoubleQuoted = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// sqlNumber 匹配独立的数字字面量。用词边界排除 `t1`、`col2` 这类标识符里的
// 数字，只替换真正的常量值（`id = 1`）。
var sqlNumber = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)

// normalizeQuery 把 SQL 里的常量替换成 `?`。
//
// 两个目的：一是避免把用户输入（手机号、邮箱、口令、身份证）落进日志，二是降低
// 语句基数——带常量值的 SQL 每条都不同，聚合时全散开。字符串与数字都替换，
// 与 pg_stat_statements 的归一化口径一致。
//
// quoteIsValue 决定双引号的处理方式：true 表示双引号包的是值（mysql / sqlite），
// 必须替换；false 表示是标识符（postgres），替换会把表名抹掉。
func normalizeQuery(sql string, quoteIsValue bool) string {
	s := sqlLiteral.ReplaceAllString(sql, "?")
	if quoteIsValue {
		s = sqlDoubleQuoted.ReplaceAllString(s, "?")
	}
	s = sqlNumber.ReplaceAllString(s, "?")
	return truncateRunes(s, queryTextMaxLen)
}

// truncateRunes 按 rune 边界截断，避免切出半个汉字。
func truncateRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
