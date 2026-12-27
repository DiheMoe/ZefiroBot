package agent

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
)

var (
	ErrProviderName  = refusal.New(refusal.Invalid, "服务商名称不能为空，不能包含空白字符，最长 20 个字")
	ErrBaseURL       = refusal.New(refusal.Invalid, "地址必须使用 https，仅本机地址可以使用 http，不能包含 ? 或 #")
	ErrAPIKey        = refusal.New(refusal.Invalid, "API Key 至少 8 个字符，只能包含英文字母、数字和半角符号")
	ErrContextLimits = refusal.New(refusal.Invalid, "上下文上限必须在 8000 到 1000000 之间，压缩后保留的 token 数至少 1000，且小于上限的一半")
	ErrPersona       = refusal.New(refusal.Invalid, fmt.Sprintf("人设最长 %d 个字", maxPersonaRunes))
	ErrModelName     = refusal.New(refusal.Invalid, "模型名不能为空，不能包含空白字符")
	ErrEffort        = refusal.New(refusal.Invalid, "推理强度只能是 "+EffortList()+"，为空表示默认")
	ErrBudget        = refusal.New(refusal.Invalid, "预算必须在 0 到 100 万美元之间")
)

func CheckProviderName(name string) error {
	if name == "" || utf8.RuneCountInString(name) > 20 || strings.ContainsFunc(name, unicode.IsSpace) {
		return ErrProviderName
	}
	return nil
}

// key 太短时，显示的“最后 4 位”就是 key 的大部分。
// 只收可见的 ASCII 字符，因为控制字符放不进请求头，汉字可能让“最后 4 位”从字的中间截断，存不进数据库。
func CheckAPIKey(key string) error {
	if len(key) < 8 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return ErrAPIKey
	}
	return nil
}

// http 只允许本机地址，否则 API key 会以明文经过网络。
// 适配器在地址后面直接接上接口的路径，地址带 ? 或 # 时路径会接进查询参数或片段里。
func CheckBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || strings.ContainsAny(raw, "?#") {
		return ErrBaseURL
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		switch u.Hostname() {
		case "localhost", "127.0.0.1", "::1":
			return nil
		}
	}
	return ErrBaseURL
}

// 上限太低时，摘要和保留的原文本身就超过它，每一轮都要压缩。
// 保留小于上限的一半，每次压缩才能腾出至少一半的空间，不会刚压缩完又要压缩，最后一轮自己就很长时除外。
// 写成 keep >= limit-keep，因为 keep 很大时 keep*2 会溢出成负数，反而通过检查。
func CheckContextLimits(limit, keep int) error {
	if limit < 8000 || limit > 1000000 || keep < 1000 || keep >= limit-keep {
		return ErrContextLimits
	}
	return nil
}

const maxPersonaRunes = 2000

func CheckPersona(text string) error {
	if utf8.RuneCountInString(text) > maxPersonaRunes {
		return ErrPersona
	}
	return nil
}

func CheckModelName(model string) error {
	if model == "" || strings.ContainsFunc(model, unicode.IsSpace) {
		return ErrModelName
	}
	return nil
}

func CheckBudget(limit *MicroUSD) error {
	if limit != nil && (*limit < 0 || *limit > MaxUSD) {
		return ErrBudget
	}
	return nil
}
