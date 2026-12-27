package bootstrap

import (
	"fmt"
	"log/slog"
	"os"
	"slices"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/imagefit"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/webpage"
)

// cmd/zefiro/Dockerfile 里的 -ldflags 按全名覆盖 version 和 commit，改名或者移到别的包时要一起改，否则发布的版本一直是 dev。
var (
	version = "dev"
	commit  = ""
)

func product() string {
	return "ZefiroBot/" + version
}

type subcommand func(base *slog.Logger) error

var childCommands = map[string]func(args []string) error{
	webpage.ExtractHTMLCommand: webpage.RunExtractHTML,
	imagefit.Command:           imagefit.Run,
}

var subcommands = map[string]subcommand{
	"serve":       runServe,
	"alertmail":   runAlertMail,
	"healthcheck": runHealthcheck,
	"migrate":     runMigrate,
}

func Main(args []string) int {
	// 子进程的标准输出只能有交给父进程的结果，所以要在建立日志之前转走，出错时只把原因写到标准错误。
	if len(args) > 0 {
		if child, ok := childCommands[args[0]]; ok {
			if err := child(args[1:]); err != nil {
				_, _ = fmt.Fprintln(os.Stderr, err)
				return 1
			}
			return 0
		}
	}
	if len(args) == 1 && args[0] == "version" {
		fmt.Println(version)
		return 0
	}
	level, levelErr := loadLogLevel()
	base := newLogger(os.Stdout, level)
	if levelErr != nil {
		base.With("component", "main").Error("配置不合法", "error", levelErr)
		return 1
	}
	if len(args) == 0 {
		base.With("component", "main").Error("缺少子命令", "available", subcommandNames())
		return 2
	}
	name := args[0]
	run, ok := subcommands[name]
	if !ok {
		base.With("component", "main").Error("未知的子命令", "command", name, "available", subcommandNames())
		return 2
	}
	logger := base.With("component", name)
	// SetDefault 也会把标准库的 log 包接进 slog，这样第三方库的日志也输出为 JSON。
	slog.SetDefault(logger)
	if err := run(base); err != nil {
		logger.Error("子命令运行失败", "error", err)
		return 1
	}
	return 0
}

func subcommandNames() []string {
	names := []string{"version"}
	for name := range subcommands {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
