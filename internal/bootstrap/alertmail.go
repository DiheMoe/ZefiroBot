package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/in/alertmanager"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/in/ops"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/smtpmail"
	"github.com/DiheMoe/ZefiroBot/internal/app/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
	"github.com/DiheMoe/ZefiroBot/internal/lib/envvar"
)

// 发告警邮件要单独一个进程，因为 serve 全部停掉时最需要发告警。
func runAlertMail(base *slog.Logger) error {
	env := envvar.New(os.Getenv)
	cfg := loadDatabaseConfig(env)
	secretKey := loadSecretKey(env)
	if err := env.Err(); err != nil {
		return err
	}
	cfg.MaxConns = 1
	logger := base.With("component", "alertmail")

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		stop()
		return fmt.Errorf("创建 PostgreSQL 连接池：%w", err)
	}
	defer pool.Close()
	mail := alertmail.New(alertmail.Deps{
		Mailboxes: postgres.NewAlertMailboxes(pool, encryption.New(secretKey)),
		Mailer:    smtpmail.Mailer{},
		Logger:    logger,
	})
	var running sync.WaitGroup
	running.Go(func() { mail.Run(ctx) })
	defer func() {
		stop()
		running.Wait()
	}()

	listener, err := net.Listen("tcp", opsAddr)
	if err != nil {
		return fmt.Errorf("监听端口 %s：%w", opsAddr, err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", ops.NewHandler(func() bool { return true }, version, commit, prometheus.DefaultGatherer))
	mux.Handle("POST /alerts", alertmanager.NewHandler(mail))
	server := newHTTPServer(recoverPanics(mux, logger), logger)
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	logger.InfoContext(ctx, "服务已启动", "listen", listener.Addr().String())
	select {
	case err := <-stopped:
		return fmt.Errorf("HTTP 服务异常退出：%w", err)
	case <-ctx.Done():
	}
	if err := shutdownHTTP(context.WithoutCancel(ctx), server, httpShutdownTimeout); err != nil {
		return fmt.Errorf("关闭 HTTP 服务：%w", err)
	}
	logger.Info("服务已退出")
	return nil
}
