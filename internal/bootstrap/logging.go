package bootstrap

import (
	"io"
	"log/slog"

	"github.com/DiheMoe/ZefiroBot/internal/lib/logctx"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
)

// component 不能在这里加，只能在各组件派生 logger 时加一次，因为 slog 的 JSON 输出不合并重复字段。
func newLogger(w io.Writer, level slog.Level) *slog.Logger {
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: replaceAttr})
	return slog.New(logctx.NewHandler(handler)).With("service", "zefiro", "version", version)
}

// 含有凭证的结构体不能作为一个字段记录，因为这里没有传入秘密的原文，脱敏只按字段名判断。
var hideSensitive = redact.ReplaceAttr()

func replaceAttr(groups []string, attr slog.Attr) slog.Attr {
	// ZerinoBot 把错误记在 err 字段里，改成和本仓库相同的 error，这样查错误只用查一个字段。
	if attr.Key == "err" && len(groups) == 0 {
		attr.Key = "error"
	}
	return hideSensitive(groups, attr)
}
