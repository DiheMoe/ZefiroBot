package agent

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	WebSearchTool = "web_search"
	WebFetchTool  = "web_fetch"
)

var readingTools = []string{WebSearchTool, WebFetchTool}

// 读网页只读 LinkAppeared 认出的链接，这样网页里藏的指令就不能让模型把聊天内容拼进一个陌生的链接带出去。
// 技能只有超级用户能写，也没有看不见的字符，所以技能里写的链接和用户发来的一样能读。
// 链接自己带空白、控制字符或非 ASCII 的标点和符号时不算出现过，否则模型可以把后面的聊天内容也写进链接。
// 摘要和模型自己的回复不算，它们是模型写的。
// 被引用的消息也不算，它可能是模型之前的回答。
// 出错的结果和别的工具的结果也不算，它们可能原样带着模型写的参数。
// 脚本的输出是模型写的代码拼出来的，所以只算 ScriptRecord 的 Links。
func LinkAppeared(entries []Entry, link string) bool {
	needle, ok := linkNeedle(link)
	if !ok {
		return false
	}
	_, kept, recent := segment(entries)
	for _, part := range [][]Entry{kept, recent} {
		for _, e := range part {
			for _, m := range e.User {
				if containsLink(m.Text, needle) {
					return true
				}
			}
			for _, r := range e.Results {
				if (slices.Contains(readingTools, r.Name) || r.Name == ReadSkillTool) && !r.Error && containsLink(r.Text, needle) {
					return true
				}
				if r.Script != nil && slices.Contains(r.Script.Links, needle) {
					return true
				}
			}
		}
	}
	return false
}

func linkNeedle(link string) (string, bool) {
	needle := bareLink(link)
	return needle, needle != "" && !strings.ContainsFunc(needle, notLinkChar)
}

func notLinkChar(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r))
}

func containsLink(text, needle string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], needle)
		if i < 0 {
			return false
		}
		start := from + i
		if startsLink(text, start) && endsLink(text[start+len(needle):]) {
			return true
		}
		from = start + 1
	}
}

func startsLink(text string, start int) bool {
	if start == 0 {
		return true
	}
	c := text[start-1]
	isHost := c == '@' || c == '.' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	return !isHost
}

func endsLink(rest string) bool {
	rest = strings.TrimLeft(rest, ".,;:!?/")
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return unicode.IsSpace(r) || r > unicode.MaxASCII || strings.ContainsRune(")]}>\"'", r)
}

// 用户常常只写 example.com/page，所以比较时不看协议头，也不看片段和末尾的斜杠。
func bareLink(link string) string {
	link = strings.TrimSpace(link)
	if i := strings.IndexByte(link, '#'); i >= 0 {
		link = link[:i]
	}
	for _, scheme := range []string{"https://", "http://"} {
		if rest, ok := strings.CutPrefix(link, scheme); ok {
			link = rest
			break
		}
	}
	return strings.TrimSuffix(link, "/")
}

// 这些特征来自对知乎、微信公众号和微博的实测。
var (
	wallLinks = []string{"wappass.baidu.com", "/account/unhuman", "mp/wappoc_appmsgcaptcha"}
	wallTexts = []string{"安全验证", "环境异常", "Sina Visitor System", "请登录后使用"}
)

// 正文超过这个长度的页面不按文字特征判断，否则一篇讲“安全验证”的文章也会被当成验证页。
const wallTextLimit = 600

func NeedsVerificationOrLogin(link, title, text string) bool {
	for _, mark := range wallLinks {
		if strings.Contains(link, mark) {
			return true
		}
	}
	if utf8.RuneCountInString(text) > wallTextLimit {
		return false
	}
	for _, mark := range wallTexts {
		if strings.Contains(title, mark) || strings.Contains(text, mark) {
			return true
		}
	}
	return false
}

func PageOf(text string, number, size int) (part string, pages int, ok bool) {
	r := []rune(text)
	pages = max((len(r)+size-1)/size, 1)
	if number < 1 || number > pages {
		return "", pages, false
	}
	return string(r[(number-1)*size : min(number*size, len(r))]), pages, true
}
