package bwrap

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const runnerToken = "the-token-of-the-runner-itself-0123456789"

var (
	repository = filepath.Join("..", "..", "..")
	sandboxes  *Sandboxes
)

// 建沙箱要有 deploy/runner/compose.yaml 里的那些设置，所以测试程序在主机上只建好一个这样的容器，再在里面运行它自己。
func TestMain(m *testing.M) {
	if os.Getenv("ZEFIRO_RUNNER_TEST") == "" {
		os.Exit(runInContainer())
	}
	var err error
	sandboxes, err = New(Config{
		Dir:    "/data/sandboxes",
		Env:    []string{"PATH=" + os.Getenv("PATH")},
		Caches: []Cache{{Shared: "/var/cache/zefiro/demo", Target: "/home/dev/.cache/demo"}},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func runInContainer() int {
	if os.Getenv("ZEFIRO_NO_DOCKER") != "" {
		fmt.Println("跳过这个包的测试：设置了 ZEFIRO_NO_DOCKER，沙箱里不能启动容器")
		return 0
	}
	name := "zefiro-runner-test-" + strconv.Itoa(os.Getpid())
	if err := buildTestImage(name); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = exec.Command("docker", "image", "rm", "--force", name).Run() }()
	binary, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	compose := func(args ...string) *exec.Cmd {
		cmd := exec.Command("docker", append([]string{"compose", "--progress", "quiet", "--project-directory", filepath.Join(repository, "deploy", "runner"), "--project-name", name, "--file", filepath.Join("testdata", "compose.yaml")}, args...)...)
		cmd.Env = append(os.Environ(), "TEST_IMAGE="+name, "TEST_BINARY="+binary, "ZEFIRO_RUNNER_TOKEN="+runnerToken,
			"CLAUDE_CODE_OAUTH_TOKEN=unused", "ZEFIRO_RUNNER_URL=unused", "ZEFIRO_RUNNER_DATA_DIR=/unused", "ZEFIRO_RUNNER_REPOS_DIR=/unused", "ZEFIRO_RUNNER_VERSION=unused")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd
	}
	defer func() { _ = compose("down", "--volumes").Run() }()
	// 这几个参数里是主机上的路径，由主机上的这个进程自己处理。
	args := slices.DeleteFunc(slices.Clone(os.Args[1:]), func(arg string) bool {
		return strings.HasPrefix(arg, "-test.testlogfile=") || strings.HasPrefix(arg, "-test.outputdir=") || strings.HasPrefix(arg, "-test.gocoverdir=")
	})
	if err := compose(append([]string{"run", "--rm", "--no-TTY", "runner"}, args...)...).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "容器里的测试：", err)
		return 1
	}
	return 0
}

func buildTestImage(name string) error {
	dir, err := os.MkdirTemp("", "zefiro-runner-test")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sandbox := filepath.Join(repository, "sandbox")
	files := []string{filepath.Join(sandbox, "task.sh"), filepath.Join(sandbox, "rules.md"), filepath.Join("testdata", "claude"), filepath.Join("testdata", "Dockerfile")}
	// 后面几个文件 Docker 自己会读，这里也读一遍，go test 才知道它们变了以后不能用缓存的结果。
	for _, src := range append(files, filepath.Join(sandbox, "seccomp.json"), filepath.Join(repository, "deploy", "runner", "compose.yaml"), filepath.Join("testdata", "compose.yaml")) {
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(src)), data, 0o644); err != nil {
			return err
		}
	}
	if out, err := exec.Command("docker", "build", "--quiet", "--tag", name, dir).CombinedOutput(); err != nil {
		return fmt.Errorf("构建测试镜像：%w\n%s", err, out)
	}
	return nil
}
