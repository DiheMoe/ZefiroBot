package envvar

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// 值不合法时各个方法返回零值，所以用到几个变量的规则要先看这些值是不是零值，免得在已经报过的错误上再报一个。
type Reader struct {
	getenv func(string) string
	errs   []error
}

func New(getenv func(string) string) *Reader {
	return &Reader{getenv: getenv}
}

func (r *Reader) Get(name string) string {
	return r.getenv(name)
}

// Compose 会把环境文件里留空的变量作为空字符串传进来，所以空值和没有设置同样处理。
func (r *Reader) Require(names ...string) {
	for _, name := range names {
		if r.getenv(name) == "" {
			r.Fail("缺少 %s", name)
		}
	}
}

func (r *Reader) Fail(format string, a ...any) {
	r.errs = append(r.errs, fmt.Errorf(format, a...))
}

func (r *Reader) Err() error {
	return errors.Join(r.errs...)
}

// 令牌和密钥会放进请求头、环境变量或者用来签名，带着空白或控制字符的值要等到第一次用到时才会失败，所以读的时候就检查。
func (r *Reader) Token(name string) string {
	value := r.getenv(name)
	if strings.ContainsFunc(value, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) {
		r.Fail("%s 的值不能含有空白或控制字符", name)
		return ""
	}
	return value
}

func (r *Reader) Origin(name string) string {
	value := r.getenv(name)
	if value == "" {
		return ""
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		r.Fail("%s 必须是 https://主机 这样的地址，不带路径", name)
		return ""
	}
	return "https://" + u.Host
}

func (r *Reader) OneOf(name string, allowed ...string) string {
	value := r.getenv(name)
	if !slices.Contains(allowed, value) {
		r.Fail("%s 的值 %q 不合法，可选值为 %s", name, value, strings.Join(allowed, "、"))
		return ""
	}
	return value
}

var logLevels = map[string]slog.Level{
	"debug": slog.LevelDebug,
	"info":  slog.LevelInfo,
	"warn":  slog.LevelWarn,
	"error": slog.LevelError,
}

func (r *Reader) LogLevel(name string) slog.Level {
	return logLevels[r.OneOf(name, "debug", "info", "warn", "error")]
}
