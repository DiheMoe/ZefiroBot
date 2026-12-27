package logctx

import (
	"context"
	"log/slog"
)

type key struct{}

// ctx 里只留一个字段，再调用一次会换掉前一次的。
func With(ctx context.Context, attr slog.Attr) context.Context {
	return context.WithValue(ctx, key{}, attr)
}

type handler struct {
	slog.Handler
}

// 返回的 handler 给带 ctx 的方法写的日志加上 With 放进 ctx 的字段。
func NewHandler(next slog.Handler) slog.Handler {
	return handler{next}
}

func (h handler) Handle(ctx context.Context, r slog.Record) error {
	if attr, ok := ctx.Value(key{}).(slog.Attr); ok {
		r = r.Clone()
		r.AddAttrs(attr)
	}
	return h.Handler.Handle(ctx, r)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{h.Handler.WithAttrs(attrs)}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{h.Handler.WithGroup(name)}
}
