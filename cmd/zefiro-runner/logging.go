package main

import (
	"io"
	"log/slog"

	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
)

// 错误和沙箱的标准错误里可能带着编码代理写的任何东西，而编码代理读得到自己环境里的令牌，所以除了按字段名脱敏，还要换掉日志里出现的令牌原文。
func newLogger(w io.Writer, level slog.Level, secrets ...string) *slog.Logger {
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: redact.ReplaceAttr(secrets...)})
	return slog.New(handler).With("service", "zefiro-runner", "version", version)
}
