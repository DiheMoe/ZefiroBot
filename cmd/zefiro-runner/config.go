package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/lib/envvar"
	"github.com/DiheMoe/ZefiroBot/internal/runner"
	"github.com/DiheMoe/ZefiroBot/internal/runner/claude"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

type config struct {
	runner.Config
	url      string
	token    string
	claude   claude.Config
	agent    *claude.CodingAgent
	logLevel slog.Level
}

func loadConfig() (config, error) {
	env := envvar.New(os.Getenv)
	env.Require("ZEFIRO_RUNNER_URL", "ZEFIRO_RUNNER_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "ZEFIRO_RUNNER_DATA_DIR")
	concurrency, err := strconv.Atoi(env.Get("ZEFIRO_RUNNER_CONCURRENCY"))
	if err != nil || concurrency < 1 {
		env.Fail("ZEFIRO_RUNNER_CONCURRENCY 必须是正整数")
	}
	cfg := config{
		// 令牌放在请求头里发给主程序，所以只接受 https 地址。
		url:      env.Origin("ZEFIRO_RUNNER_URL"),
		token:    env.Token("ZEFIRO_RUNNER_TOKEN"),
		logLevel: env.LogLevel("ZEFIRO_LOG_LEVEL"),
		claude: claude.Config{
			Token:  env.Token("CLAUDE_CODE_OAUTH_TOKEN"),
			Model:  env.Get("ZEFIRO_RUNNER_MODEL"),
			Effort: env.OneOf("ZEFIRO_RUNNER_EFFORT", claude.Efforts...),
		},
		Config: runner.Config{
			ID:          env.Get("ZEFIRO_RUNNER_ID"),
			Version:     version,
			DataDir:     loadDataDir(env),
			Repos:       loadRepos(env),
			Concurrency: concurrency,
			IdleTimeout: duration(env, "ZEFIRO_RUNNER_IDLE_TIMEOUT"),
			MaxDuration: duration(env, "ZEFIRO_RUNNER_MAX_DURATION"),
		},
	}
	if cfg.token != "" && len(cfg.token) < 32 {
		env.Fail("ZEFIRO_RUNNER_TOKEN 至少要 32 个字符")
	}
	if cfg.claude.Token != "" {
		if cfg.agent, err = claude.New(cfg.claude); err != nil {
			env.Fail("%w", err)
		}
	}
	if !api.ValidName(cfg.ID) {
		env.Fail("ZEFIRO_RUNNER_ID 只能有字母、数字、点、下划线和连字符，不能以点或连字符开头，最长 64 个字符")
	}
	if utf8.RuneCountInString(version) > api.MaxVersionRunes {
		env.Fail("版本号 %q 超过了 %d 个字", version, api.MaxVersionRunes)
	}
	if strings.ContainsFunc(cfg.claude.Model, unicode.IsSpace) {
		env.Fail("ZEFIRO_RUNNER_MODEL 的值不能含有空白")
	}
	return cfg, env.Err()
}

func loadDataDir(env *envvar.Reader) string {
	dir := env.Get("ZEFIRO_RUNNER_DATA_DIR")
	if dir == "" {
		return ""
	}
	switch info, err := os.Stat(dir); {
	case !filepath.IsAbs(dir) || filepath.Clean(dir) != dir:
		env.Fail("ZEFIRO_RUNNER_DATA_DIR 必须是不带多余斜杠的绝对路径")
	case err != nil || !info.IsDir():
		env.Fail("ZEFIRO_RUNNER_DATA_DIR 指向的 %s 不是一个目录，它要按宿主机上相同的路径挂进 Runner 的容器", dir)
	default:
		return dir
	}
	return ""
}

// Runner 自己不运行 git，所以只认两种样子：路径下面有 .git 目录，或者路径本身是一个裸仓库。
// 用 git worktree 建出来的工作树里 .git 是一个文件，这种路径不接受，登记时填主仓库的路径。
func loadRepos(env *envvar.Reader) map[string]string {
	repos := map[string]string{}
	value := env.Get("ZEFIRO_RUNNER_REPOS")
	if value == "" {
		return repos
	}
	for entry := range strings.SplitSeq(value, ",") {
		name, path, ok := strings.Cut(strings.TrimSpace(entry), "=")
		switch {
		case !ok || !api.ValidName(name):
			env.Fail("ZEFIRO_RUNNER_REPOS 里的 %q 不是 名字=路径 的样子，名字只能有字母、数字、点、下划线和连字符", entry)
			return nil
		case !filepath.IsAbs(path) || filepath.Clean(path) != path:
			env.Fail("ZEFIRO_RUNNER_REPOS 里 %s 的路径必须是不带多余斜杠的绝对路径", name)
			return nil
		}
		if _, dup := repos[name]; dup {
			env.Fail("ZEFIRO_RUNNER_REPOS 里 %s 出现了两次", name)
			return nil
		}
		gitDir := filepath.Join(path, ".git")
		if info, err := os.Stat(gitDir); err != nil || !info.IsDir() {
			gitDir = path
		}
		for _, part := range []string{"HEAD", "objects"} {
			if _, err := os.Stat(filepath.Join(gitDir, part)); err != nil {
				env.Fail("ZEFIRO_RUNNER_REPOS 里 %s 的路径 %s 不是一个 git 仓库，它要按宿主机上相同的路径挂进 Runner 的容器", name, path)
				return nil
			}
		}
		if _, err := os.Stat(filepath.Join(gitDir, "shallow")); err == nil {
			env.Fail("ZEFIRO_RUNNER_REPOS 里 %s 是浅克隆，任务的提交存不下来，先用 git fetch --unshallow 取回完整的历史", name)
			return nil
		}
		repos[name] = gitDir
	}
	if len(repos) > api.MaxRepos {
		env.Fail("ZEFIRO_RUNNER_REPOS 最多登记 %d 个仓库", api.MaxRepos)
		return nil
	}
	return repos
}

func duration(env *envvar.Reader, name string) time.Duration {
	value := env.Get(name)
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		env.Fail("%s 的值 %q 不合法，要写成 20m、4h 这样的时长", name, value)
		return 0
	}
	return d
}
