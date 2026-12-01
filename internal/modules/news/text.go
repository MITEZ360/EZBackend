package news

import (
	"html"
	"regexp"
	"strings"

	"github.com/MITEZ360/tenon/internal/model"
)

var (
	reFenceLine = regexp.MustCompile("(?m)^\\s{0,3}(```|~~~).*$")
	reMDImage   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reMDLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reMDRefLink = regexp.MustCompile(`(?m)^\s{0,3}\[[^\]]+\]:\s*\S+.*$`)
	reMDInline  = regexp.MustCompile("`+([^`]*)`+")
	reMDHeading = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s+`)
	reMDQuote   = regexp.MustCompile(`(?m)^\s{0,3}>\s?`)
	reMDList    = regexp.MustCompile(`(?m)^\s{0,3}([-*+]|\d+[.)])\s+`)
	reMDEmph    = regexp.MustCompile(`\*\*[^*\n]+\*\*|__[^_\n]+__|~~[^~\n]+~~`)
	// RE2 不支持反向引用，脚本与样式各写一条
	reScriptTag = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	reStyleTag  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	reHTMLEnd   = regexp.MustCompile(`(?i)</(p|div|br|li|tr|h[1-6]|blockquote|pre|section)>`)
	reHTMLTag   = regexp.MustCompile(`(?s)<[^>]*>`)
)

// NormalizeFormat 归一化正文格式标注。
//
// 空值视为纯文本而不是报错：上线时存量数据没有这个字段，老爬虫也不会传，
// 让它们继续工作比强制升级更重要。非法值返回 ok=false，由调用方决定
// 是整批拒绝（推送）还是直接报错（管理端编辑）。
func NormalizeFormat(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", model.ContentFormatPlain:
		return model.ContentFormatPlain, true
	case model.ContentFormatMarkdown:
		return model.ContentFormatMarkdown, true
	case model.ContentFormatHTML:
		return model.ContentFormatHTML, true
	}
	return "", false
}

// PlainText 取出正文里人眼能看到的文字，用于字数统计与摘要截取。
//
// 不剥标记会得到两个错误结果：一篇 3000 字的文章因为 `##`、`**`、链接语法
// 算成 5000 字；自动摘要以 "# 标题" 或 "<p>" 开头，列表里一片乱码。
// 这里的实现刻意保守——只去掉确定是标记的部分，宁可多留也不吃掉正文。
func PlainText(format, content string) string {
	switch format {
	case model.ContentFormatMarkdown:
		content = stripMarkdown(content)
	case model.ContentFormatHTML:
		content = stripHTML(content)
	}
	return squeezeSpace(content)
}

func stripMarkdown(s string) string {
	s = reFenceLine.ReplaceAllString(s, "")
	s = reMDRefLink.ReplaceAllString(s, "")
	s = reMDImage.ReplaceAllString(s, "$1")
	s = reMDLink.ReplaceAllString(s, "$1")
	s = reMDInline.ReplaceAllString(s, "$1")
	s = reMDHeading.ReplaceAllString(s, "")
	s = reMDQuote.ReplaceAllString(s, "")
	s = reMDList.ReplaceAllString(s, "")
	// 只处理成对的强调标记。单个 * 或 _ 在正文里可能是乘法、下划线变量名，
	// 一刀切会吃掉真实字符——字数少算比多算更难发现。
	s = reMDEmph.ReplaceAllStringFunc(s, func(m string) string {
		return strings.NewReplacer("**", "", "__", "", "~~", "").Replace(m)
	})
	return stripHTML(s)
}

func stripHTML(s string) string {
	s = reScriptTag.ReplaceAllString(s, "")
	s = reStyleTag.ReplaceAllString(s, "")
	// 块级结束标签换成空格，避免 "第一段</p><p>第二段" 粘成一个词
	s = reHTMLEnd.ReplaceAllString(s, " ")
	s = reHTMLTag.ReplaceAllString(s, "")
	return html.UnescapeString(s)
}

// squeezeSpace 把连续空白压成一个空格，并去掉首尾空白。
// 只压空白、不删字：Markdown 表格靠成排空格对齐，直接算进去会让
// 字数虚高几千；而正文里的每个字都要保留。
func squeezeSpace(s string) string {
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}
