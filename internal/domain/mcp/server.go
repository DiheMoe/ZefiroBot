package mcp

import (
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	ErrServerName  = refusal.New(refusal.Invalid, "名称只能包含小写字母、数字、下划线和连字符，以字母开头，最长 30 个字符")
	ErrDescription = refusal.New(refusal.Invalid, "说明不能为空，不能包含换行，最长 60 个字")
	ErrServerURL   = refusal.New(refusal.Invalid, "地址必须使用 https，开启“允许 HTTP 地址”后可以使用 http，不能包含用户名和 #")
	ErrHeaders     = refusal.New(refusal.Invalid, "请求头最多 20 个，名称只能包含字母、数字和连字符等 HTTP 允许的字符，值不能为空，不能包含换行，最长 4096 字节")
)

// 服务名里不能有点，因为工具名里可以有，SplitFullName 要按第一个点拆开完整的名字。
var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,29}$`)

var headerNamePattern = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// HeadersUnreadable 为 true 时 Headers 是 nil，这不表示没有请求头，这个服务用不了。
type Server struct {
	ID                int64
	Name              string
	Description       string
	URL               string
	Headers           map[string]string
	HeadersUnreadable bool
	Enabled           bool
	SuperUserOnly     bool
	AllowHTTP         bool
	Tools             []string
	Skipped           int
	FirstSkipped      string
	RefreshedAt       time.Time
	RefreshError      string
	RefreshFailedAt   time.Time
}

// 地址的 path 和 query 里可能有密钥，请求头里有凭证，日志里只写名字和主机。
func (s Server) LogValue() slog.Value {
	host := ""
	if u, err := url.Parse(s.URL); err == nil {
		host = u.Host
	}
	return slog.GroupValue(slog.String("name", s.Name), slog.String("host", host))
}

var credentialWords = []string{"auth", "token", "key", "secret", "password", "cookie", "session"}

// 只取名字像凭证的请求头，因为 Notion-Version 这类值会正常出现在工具的结果里，把它们也隐藏掉就改了结果。
func (s Server) Credentials() []string {
	var values []string
	for name, value := range s.Headers {
		lower := strings.ToLower(name)
		if slices.ContainsFunc(credentialWords, func(w string) bool { return strings.Contains(lower, w) }) {
			values = append(values, value)
		}
	}
	return values
}

func (s Server) Permission() plugin.Permission {
	if s.SuperUserOnly {
		return plugin.SuperUserOnly
	}
	return plugin.Everyone
}

func CheckName(name string) error {
	if !namePattern.MatchString(name) {
		return ErrServerName
	}
	return nil
}

func CheckDescription(text string) error {
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > 60 || strings.ContainsAny(text, "\r\n") {
		return ErrDescription
	}
	return nil
}

// http 要超级用户对这个服务明确允许，否则请求头里的凭证会以明文经过网络。
func CheckURL(raw string, allowHTTP bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || strings.Contains(raw, "#") {
		return ErrServerURL
	}
	if u.Scheme == "https" || u.Scheme == "http" && allowHTTP {
		return nil
	}
	return ErrServerURL
}

type HeaderTwice string

func (e HeaderTwice) Error() string {
	return fmt.Sprintf("请求头 %s 重复，名称不区分大小写", string(e))
}

func (HeaderTwice) Unwrap() error { return ErrHeaders }

func CheckHeaders(headers map[string]string) error {
	if len(headers) > 20 {
		return ErrHeaders
	}
	seen := make(map[string]bool, len(headers))
	for _, name := range HeaderNames(headers) {
		value := headers[name]
		if !headerNamePattern.MatchString(name) || value == "" || len(value) > 4096 || strings.ContainsFunc(value, invalidInHeader) {
			return ErrHeaders
		}
		key := strings.ToLower(name)
		if seen[key] {
			return HeaderTwice(name)
		}
		seen[key] = true
	}
	return nil
}

func invalidInHeader(r rune) bool {
	return r != '\t' && unicode.IsControl(r)
}

func HeaderNames(headers map[string]string) []string {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
