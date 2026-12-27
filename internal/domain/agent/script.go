package agent

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/DiheMoe/ZefiroBot/internal/lib/canonjson"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
)

const (
	RunCodeTool = "run_code"

	ScriptCodeLimit = 32 << 10
	// 工具的结果不算进脚本的内存上限，所以单个结果要另外限制。
	ScriptDataLimit = 1 << 20
	// 一轮里所有脚本合计。
	ScriptCallLimit = 40

	scriptArgsShown = 2000
)

// Links 是脚本读到又打印出来的链接，去掉了协议头。
type ScriptRecord struct {
	Links []string
	Calls []ScriptCall
}

type ScriptCall struct {
	Name     string
	Args     string
	Error    bool
	Duration time.Duration
}

func ScriptCode(args json.RawMessage) (string, error) {
	var given struct {
		Code string `json:"code"`
	}
	err := json.Unmarshal(args, &given)
	return given.Code, err
}

func NewScriptCall(name string, args json.RawMessage) ScriptCall {
	return ScriptCall{Name: name, Args: truncate.RunesEllipsis(string(args), scriptArgsShown)}
}

// 脚本里写字典比写 JSON 文本自然，所以 call_tool 的 arguments 是一个对象时换成它的 JSON 文本。
func ScriptArgs(tool string, args json.RawMessage) json.RawMessage {
	if tool != CallToolTool {
		return args
	}
	var given map[string]json.RawMessage
	if json.Unmarshal(args, &given) != nil {
		return args
	}
	arguments, err := canonjson.Object(given["arguments"])
	if err != nil {
		return args
	}
	given["arguments"], _ = json.Marshal(string(arguments))
	changed, _ := json.Marshal(given)
	return changed
}

const (
	seenLinksPerText = 500
	printedLinkLimit = 50
	linkCuts         = 8
	linkEnds         = ".,;:!?)]}|*"
)

var linkStart = regexp.MustCompile(`https?://`)

// SeenLinks 是脚本从搜索结果和网页里读到的链接。
type SeenLinks map[string]bool

// 每段文字只认前 seenLinksPerText 个链接，因为恶意的网页可以列出上万个，让脚本用“读哪一个”把聊天内容编码带出去。
func (s SeenLinks) Collect(tool string, data json.RawMessage) {
	if !slices.Contains(readingTools, tool) {
		return
	}
	// 在解码以后的文字里找，因为 JSON 原文里的 & 可能写成 \u0026。
	var value any
	if json.Unmarshal(data, &value) != nil {
		return
	}
	s.readValue(value)
}

func (s SeenLinks) readValue(value any) {
	switch v := value.(type) {
	case string:
		// 搜索结果的 url 这样整段就是一个链接时，里面的单引号这类字符也是链接的一部分，不能在那里断开。
		if needle, ok := linkNeedle(v); ok && (strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://")) {
			s[needle] = true
		}
		for _, link := range linksIn(v, seenLinksPerText) {
			for _, form := range linkForms(link) {
				if endsLink(link[len(form):]) {
					s[bareLink(form)] = true
				}
			}
		}
	case []any:
		for _, item := range v {
			s.readValue(item)
		}
	case map[string]any:
		for _, item := range v {
			s.readValue(item)
		}
	}
}

func (s SeenLinks) Has(link string) bool {
	needle, ok := linkNeedle(link)
	return ok && s[needle]
}

// Printed 返回 output 里脚本读到过的链接。
// output 是模型写的代码拼出来的，里面别的链接可能带着聊天内容，所以不算。
func (s SeenLinks) Printed(output string) []string {
	var links []string
	for _, link := range linksIn(output, printedLinkLimit) {
		forms := linkForms(link)
		if i := slices.IndexFunc(forms, s.Has); i >= 0 && !slices.Contains(links, bareLink(forms[i])) {
			links = append(links, bareLink(forms[i]))
		}
	}
	return links
}

func linksIn(text string, limit int) []string {
	var links []string
	for part := range strings.FieldsFuncSeq(text, func(r rune) bool { return notLinkChar(r) || strings.ContainsRune("\"'`<>\\", r) }) {
		from := -1
		for _, at := range linkStart.FindAllStringIndex(part, limit) {
			// 前面不是标点时，这是写在另一个链接里的链接。
			if from >= 0 && !strings.ContainsRune(linkEnds+"([", rune(part[at[0]-1])) {
				continue
			}
			if from >= 0 {
				links = append(links, part[from:at[0]])
			}
			from = at[0]
		}
		if from >= 0 {
			links = append(links, part[from:])
		}
		if len(links) >= limit {
			return links[:limit]
		}
	}
	return links
}

// 链接后面可能紧跟着标点和别的文字，所以除了整段，还有几个更短的写法。
func linkForms(link string) []string {
	forms := []string{link}
	cut := func(link string) {
		for range linkCuts {
			end := strings.LastIndexAny(link, linkEnds)
			if end < 0 {
				return
			}
			link = link[:end]
			forms = append(forms, link)
		}
	}
	cut(link)
	if i := strings.IndexFunc(link, func(r rune) bool { return r > unicode.MaxASCII }); i >= 0 {
		forms = append(forms, link[:i])
		cut(link[:i])
	}
	return forms
}
