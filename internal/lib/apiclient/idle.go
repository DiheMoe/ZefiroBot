package apiclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

var errIdle = errors.New("太久没有收到新的数据")

type resetKey struct{}

// 只有经由 idleTransport 发出的请求，读到响应体才算活动。
func withIdleTimeout(parent context.Context, d time.Duration) (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(parent)
	timer := time.AfterFunc(d, func() { cancel(errIdle) })
	ctx = context.WithValue(ctx, resetKey{}, func() { timer.Reset(d) })
	stop = func() {
		timer.Stop()
		cancel(context.Canceled)
	}
	return ctx, stop
}

func markIdle(ctx context.Context, err error) error {
	if errors.Is(context.Cause(ctx), errIdle) {
		return fmt.Errorf("%w：%w", errIdle, err)
	}
	return err
}

// 模型思考时服务商只发 ping 事件或保活的注释行，注释行不会作为事件交给适配器，所以计时只能在读响应体的地方重置。
type idleTransport struct {
	base http.RoundTripper
}

func (t idleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if reset, ok := req.Context().Value(resetKey{}).(func()); ok && resp != nil {
		resp.Body = idleBody{ReadCloser: resp.Body, reset: reset}
	}
	return resp, err
}

type idleBody struct {
	io.ReadCloser
	reset func()
}

func (b idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.reset()
	}
	return n, err
}
