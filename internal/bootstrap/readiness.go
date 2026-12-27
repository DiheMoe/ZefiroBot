package bootstrap

import (
	"context"
	"log/slog"
	"regexp"
	"sync/atomic"
	"time"
)

const readinessInterval = 5 * time.Second

type lifecycle struct {
	started           atomic.Bool
	dependenciesReady atomic.Bool
	stopping          atomic.Bool
}

func (l *lifecycle) ready() bool {
	return l.started.Load() && l.dependenciesReady.Load() && !l.stopping.Load()
}

// 网络错误里有本机的临时端口，例如 read tcp 10.0.0.1:52034->10.0.0.2:5432，不去掉的话同一个原因会反复记日志。
var localAddress = regexp.MustCompile(`\S+->`)

func comparableError(err error) string {
	return localAddress.ReplaceAllString(err.Error(), "")
}

func watchReadiness(ctx context.Context, check func(context.Context) error, ready, stopping *atomic.Bool, logger *slog.Logger) {
	ticker := time.NewTicker(readinessInterval)
	defer ticker.Stop()
	var last error
	for first := true; ; first = false {
		checkCtx, cancel := context.WithTimeout(ctx, readinessInterval)
		err := check(checkCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		ready.Store(err == nil)
		switch {
		case stopping.Load():
			// 开始退出以后，实例是有意不就绪的，所以不记依赖检查的结果。
		case err != nil && (first || last == nil || comparableError(err) != comparableError(last)):
			logger.WarnContext(ctx, "依赖检查未通过，实例未就绪", "error", err)
		case err == nil && (first || last != nil):
			logger.InfoContext(ctx, "依赖检查通过")
		}
		last = err
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
