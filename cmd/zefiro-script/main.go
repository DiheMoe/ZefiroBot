//go:build nanocell

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/envvar"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	"github.com/DiheMoe/ZefiroBot/internal/script"
	"github.com/DiheMoe/ZefiroBot/internal/script/nanocell"
)

const (
	scriptAddr = ":8090"
	opsAddr    = ":9090"

	healthcheckTimeout = 2 * time.Second
	// 留给入口发现 /readyz 失败并摘除本实例的时间。
	drainDelay = 5 * time.Second
	// 和 drainDelay 加起来要短于 Compose 里的 stop_grace_period。
	stopTimeout = 15 * time.Second
)

// 发布构建通过 -ldflags "-X main.version=... -X main.commit=..." 覆盖。
var (
	version = "dev"
	commit  = ""
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	command := ""
	if len(args) == 1 {
		command = args[0]
	}
	switch command {
	case script.ChildCommand:
		if err := runScript(); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "version":
		fmt.Println(version)
		return 0
	}
	env := envvar.New(os.Getenv)
	level := env.LogLevel("ZEFIRO_LOG_LEVEL")
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level, ReplaceAttr: redact.ReplaceAttr()})).
		With("service", "zefiro-script", "version", version, "component", "script")
	if err := env.Err(); err != nil {
		logger.Error("配置不合法", "error", err)
		return 1
	}
	var err error
	switch command {
	case "serve":
		err = serve(logger)
	case "healthcheck":
		err = healthcheck()
	default:
		logger.Error("子命令只有 serve、run、healthcheck 和 version")
		return 2
	}
	if err != nil {
		logger.Error("子命令运行失败", "command", command, "error", err)
		return 1
	}
	return 0
}

func runScript() error {
	engine, err := nanocell.New()
	if err != nil {
		return err
	}
	return script.RunChild(os.Stdin, os.Stdout, engine, script.ChildMemory)
}

func serve(logger *slog.Logger) error {
	// 把标准库 log 包接入 slog，这样 net/http 自己记的日志也是 JSON。
	slog.SetDefault(logger)
	if _, err := nanocell.New(); err != nil {
		return err
	}
	signals, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	// 第一个信号到达后恢复信号的默认处理，这样第二个信号会立刻结束进程。
	context.AfterFunc(signals, stop)

	scripts, err := net.Listen("tcp", scriptAddr)
	if err != nil {
		return fmt.Errorf("监听 %s：%w", scriptAddr, err)
	}
	defer func() { _ = scripts.Close() }()
	ops, err := net.Listen("tcp", opsAddr)
	if err != nil {
		return fmt.Errorf("监听运维端口 %s：%w", opsAddr, err)
	}
	var stopping atomic.Bool
	opsServer := &http.Server{Handler: opsHandler(&stopping), ReadHeaderTimeout: healthcheckTimeout}
	defer func() { _ = opsServer.Close() }()

	running, kill := context.WithCancel(context.Background())
	defer kill()
	failed := make(chan error, 1)
	go func() { failed <- opsServer.Serve(ops) }()
	served := make(chan error, 1)
	go func() { served <- script.NewServer(logger).Serve(running, scripts) }()
	logger.Info("脚本服务已启动")

	select {
	case err := <-failed:
		return fmt.Errorf("运维端口：%w", err)
	case err := <-served:
		return err
	case <-signals.Done():
	}
	stopping.Store(true)
	logger.Info("开始退出，等待入口摘除本实例", "drain_ms", drainDelay.Milliseconds())
	time.Sleep(drainDelay)
	_ = scripts.Close()
	time.AfterFunc(stopTimeout, kill)
	err = <-served
	logger.Info("脚本服务已退出")
	return err
}

func opsHandler(stopping *atomic.Bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if stopping.Load() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"version": version, "commit": commit})
	})
	return mux
}

func healthcheck() error {
	ctx, cancel := context.WithTimeout(context.Background(), healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1"+opsAddr+"/readyz", nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return fmt.Errorf("请求就绪检查：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return errors.New("没有就绪")
	}
	return nil
}
