package bootstrap

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"
)

// 端口固定，因为 Traefik 的路由标签和 Kubernetes 的 Service 都要写死它们，配成别的值只会让路由断掉。
const (
	publicAddr = ":8080"
	opsAddr    = ":9090"
)

func newHTTPServer(handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// 要长过最慢的路由，也就是网页上拉取 MCP 服务工具列表的 100 秒。
		WriteTimeout: 2 * time.Minute,
		IdleTimeout:  2 * time.Minute,
		ErrorLog:     slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
}

// net/http 恢复 panic 时会把堆栈拼进日志消息，而堆栈要写在单独的 stack 字段里。
func recoverPanics(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			value := recover()
			if value == nil {
				return
			}
			if err, ok := value.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(value)
			}
			// 只能记路由的模式，因为路径里可能有原文的令牌或者别人的 openid。
			logger.ErrorContext(r.Context(), "处理 HTTP 请求时发生 panic",
				"error", fmt.Sprint(value),
				"method", r.Method,
				"route", r.Pattern,
				"stack", string(debug.Stack()),
			)
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}()
		next.ServeHTTP(w, r)
	})
}
