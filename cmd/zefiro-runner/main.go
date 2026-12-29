package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/DiheMoe/ZefiroBot/internal/runner"
	"github.com/DiheMoe/ZefiroBot/internal/runner/bwrap"
	"github.com/DiheMoe/ZefiroBot/internal/runner/mainapi"
)

// 发布构建通过 -ldflags "-X main.version=..." 覆盖。
var version = "dev"

// Shared 要和 deploy/runner/compose.yaml 里缓存卷挂载的路径相同。
var caches = []bwrap.Cache{
	{Shared: "/var/cache/zefiro/gomod", Target: "/home/dev/go/pkg/mod"},
	{Shared: "/var/cache/zefiro/gocache", Target: "/home/dev/.cache/go-build"},
	{Shared: "/var/cache/zefiro/npm", Target: "/home/dev/.npm"},
}

// 沙箱只从 Runner 的环境里拿到这几个镜像设好的变量，因为 Runner 自己的令牌也在环境变量里。
var toolchainEnv = []string{"PATH", "GOPATH", "GOCACHE", "GOTOOLCHAIN", "DISABLE_AUTOUPDATER", "DISABLE_TELEMETRY", "DISABLE_ERROR_REPORTING", "ZEFIRO_NO_DOCKER", "PLAYWRIGHT_BROWSERS_PATH", "NODE_PATH"}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 1 && args[0] == "version" {
		fmt.Println(version)
		return 0
	}
	cfg, cfgErr := loadConfig()
	logger := newLogger(os.Stdout, cfg.logLevel, cfg.token, cfg.claude.Token).With("component", "runner")
	switch {
	case cfgErr != nil:
		logger.Error("配置不合法", "error", cfgErr)
		return 1
	case len(args) != 1 || args[0] != "run":
		logger.Error("子命令只有 run 和 version")
		return 2
	}
	// 把标准库 log 包接入 slog，这样 net/http 自己记的日志也是 JSON。
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	// 第一个信号到达后恢复信号的默认处理，这样第二个信号会立刻结束进程。
	context.AfterFunc(ctx, stop)

	var env []string
	for _, name := range toolchainEnv {
		env = append(env, name+"="+os.Getenv(name))
	}
	sandboxes, err := bwrap.New(bwrap.Config{Dir: filepath.Join(cfg.DataDir, "sandboxes"), Env: env, Caches: caches}, logger)
	if err != nil {
		logger.Error("Runner 运行失败", "error", err)
		return 1
	}
	r := runner.New(cfg.Config, mainapi.New(cfg.url, cfg.token, "zefiro-runner/"+version), cfg.agent, sandboxes, logger)
	if err := r.Run(ctx); err != nil {
		logger.Error("Runner 运行失败", "error", err)
		return 1
	}
	logger.Info("Runner 已退出")
	return 0
}
