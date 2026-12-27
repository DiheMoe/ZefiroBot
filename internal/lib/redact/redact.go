package redact

import (
	"cmp"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const Hidden = "[已隐藏]"

// 比 minSecret 个字节短的片段不换，例如 Bearer，否则正常的文字会被换坏，凭证都比它长。
const minSecret = 8

var sensitiveKeyParts = []string{"token", "password", "secret", "authorization"}

// 字段名里的 tokens 不算，因为它在这个应用里是大模型用量的计数，例如 input_tokens。
func ReplaceAttr(secrets ...string) func(groups []string, attr slog.Attr) slog.Attr {
	return func(_ []string, attr slog.Attr) slog.Attr {
		key := strings.ReplaceAll(strings.ToLower(attr.Key), "tokens", "")
		for _, part := range sensitiveKeyParts {
			if strings.Contains(key, part) {
				return slog.String(attr.Key, Hidden)
			}
		}
		if len(secrets) == 0 || attr.Value.Kind() != slog.KindAny && attr.Value.Kind() != slog.KindString {
			return attr
		}
		text := attr.Value.String()
		if scrubbed := Secrets(text, secrets...); scrubbed != text {
			attr.Value = slog.StringValue(scrubbed)
		}
		return attr
	}
}

func Secrets(text string, secrets ...string) string {
	return Replace(text, secrets, nil)
}

// 返回的错误只有 Error() 的文字脱敏过，原来的 err 仍可能带着秘密。
// 所以不能用 %#v 打印返回的错误，也不能把解包出来的错误写进日志。
func ReplaceMessage(err error, text string) error {
	return &replaced{text: text, err: err}
}

type replaced struct {
	text string
	err  error
}

func (e *replaced) Error() string {
	return e.text
}

func (e *replaced) Unwrap() error {
	return e.err
}

// 每个值里用空白隔开的每一段也要换，例如 Bearer 后面的令牌。
// words 用于可能是普通词的片段，例如地址里的一段路径，所以只在前后不连着字母、数字和下划线时换。
// 所有片段按长度从长到短一起换，否则短的片段是长的一部分时，长的只换掉一半，后半段照样露出来。
func Replace(text string, secrets, words []string) string {
	type fragment struct {
		text string
		word bool
	}
	var all []fragment
	for _, list := range []struct {
		values []string
		word   bool
	}{{secrets, false}, {words, true}} {
		for _, v := range list.values {
			for _, part := range append(strings.Fields(v), v) {
				if len(part) >= minSecret {
					all = append(all, fragment{part, list.word})
				}
			}
		}
	}
	slices.SortStableFunc(all, func(a, b fragment) int { return cmp.Compare(len(b.text), len(a.text)) })
	for _, f := range all {
		text = replaceOne(text, f.text, f.word)
	}
	return text
}

// v 前面是 %2F 或者 \n、\u003d 这样的转义时不算连着，否则编码过的地址和 JSON 里的片段都换不掉。
func replaceOne(text, v string, word bool) string {
	var b strings.Builder
	for {
		i, j := find(text, v)
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		joined := i > 0 && wordByte(text[i-1]) && wordByte(v[0]) && !afterEscape(text[:i]) || j < len(text) && wordByte(text[j]) && wordByte(v[len(v)-1])
		if word && joined {
			b.WriteString(text[:j])
		} else {
			b.WriteString(text[:i] + Hidden)
		}
		text = text[j:]
	}
}

func find(text, v string) (start, end int) {
	for i := range len(text) {
		if text[i] != v[0] && text[i] != '\\' {
			continue
		}
		if n := match(text[i:], v); n > 0 {
			return i, i + n
		}
	}
	return -1, -1
}

// JSON 里的 JSON 每多套一层，反斜杠就翻一倍。
const maxBackslashes = 8

// match 返回 text 开头的 v 占多少字节，不是 v 时返回 0。
// v 里的字符写成 \/ 或者 \u003d 这样的 JSON 转义也算，因为模型和脚本解析以后看到的就是原文。
func match(text, v string) int {
	n := 0
	for v != "" {
		r, size := utf8.DecodeRuneInString(v)
		char := v[:size]
		v = v[size:]
		if strings.HasPrefix(text[n:], char) {
			n += size
			continue
		}
		slashes := 0
		for slashes < maxBackslashes && strings.HasPrefix(text[n+slashes:], `\`) {
			slashes++
		}
		escaped := text[n+slashes:]
		switch {
		case slashes == 0:
			return 0
		case strings.HasPrefix(escaped, char):
			n += slashes + size
		case len(escaped) >= 5 && strings.EqualFold(escaped[:5], fmt.Sprintf("u%04x", r)):
			n += slashes + 5
		default:
			return 0
		}
	}
	return n
}

func wordByte(b byte) bool {
	return b == '_' || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}

const longestEscape = len(`\u003d`)

var endsWithEscape = regexp.MustCompile(`(%[0-9A-Fa-f]{2}|\\[bfnrt]|\\u[0-9A-Fa-f]{4})$`)

func afterEscape(before string) bool {
	return endsWithEscape.MatchString(before[max(len(before)-longestEscape, 0):])
}
