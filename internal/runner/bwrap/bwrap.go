package bwrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/publicaddr"
	"github.com/DiheMoe/ZefiroBot/internal/lib/rmtree"
	"github.com/DiheMoe/ZefiroBot/internal/runner"
)

const (
	home = "/home/dev"
	// 套接字的路径有长度上限，所以 sockets 不放在数据目录里。
	// sandbox/task.sh 里写着同样的 proxySocket 和 proxyAddress，要一起改。
	sockets      = "/run/zefiro"
	proxySocket  = "/run/zefiro/proxy.sock"
	proxyAddress = "127.0.0.1:3128"

	gitMemory    = 2 << 30
	gitCPUs      = 2
	gitProcesses = 256

	checkTimeout  = 30 * time.Second
	removeTimeout = time.Minute
	maxOutput     = 4 << 10
)

// Dir 要在一个支持 overlay 写入层的文件系统上，每个沙箱在里面占一个以任务号命名的目录。
type Config struct {
	Dir    string
	Env    []string
	Caches []Cache
}

// 沙箱只读 Shared 里的内容，自己写的留在自己的目录里，所以一个任务改不了别的任务用的缓存。
type Cache struct {
	Shared string
	Target string
}

// 沙箱里运行的是 sandbox/task.sh。
// 传给它的环境变量、挂载的路径、退出码和它写出的文件是两边的约定，写在 sandbox/README.md 里，要一起改。
type Sandboxes struct {
	cfg Config
	log *slog.Logger
}

var _ runner.Sandboxes = (*Sandboxes)(nil)

func New(cfg Config, logger *slog.Logger) (*Sandboxes, error) {
	if err := delegateCgroup(); err != nil {
		return nil, err
	}
	return &Sandboxes{cfg: cfg, log: logger}, nil
}

func (s *Sandboxes) Check(ctx context.Context) error {
	const name = "check"
	if err := s.discard(name); err != nil {
		return err
	}
	if err := s.prepare(name); err != nil {
		return err
	}
	defer func() { _ = s.discard(name) }()
	stopProxy, err := newProxy(publicaddr.Is).listen(socketOf(name))
	if err != nil {
		return err
	}
	defer stopProxy()
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	args := append(isolation(name), s.privateMounts(name)...)
	if _, err := run(ctx, name, limits{memory: gitMemory, cpus: gitCPUs, processes: gitProcesses}, append(args, "--", "true"), s.env()); err != nil {
		return fmt.Errorf("沙箱启动不了，要用 deploy/runner/compose.yaml 里的安全设置运行 Runner：%w", err)
	}
	return nil
}

// Runner 的容器退出时，里面的沙箱都跟着结束，所以上一次运行留下的只有目录。
func (s *Sandboxes) RemoveLeftovers() ([]int64, error) {
	left, err := os.ReadDir(s.cfg.Dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("找上一次运行留下的沙箱：%w", err)
	}
	var tasks []int64
	for _, entry := range left {
		taskID, err := strconv.ParseInt(entry.Name(), 10, 64)
		if err != nil {
			s.removeTree(filepath.Join(s.cfg.Dir, entry.Name()))
			continue
		}
		if err := s.discard(entry.Name()); err != nil {
			s.log.Error("删除上一次运行留下的沙箱失败", "task", taskID, "error", err)
			continue
		}
		tasks = append(tasks, taskID)
	}
	return tasks, nil
}

func (s *Sandboxes) Create(spec runner.SandboxSpec) (runner.Sandbox, error) {
	name := strconv.FormatInt(spec.TaskID, 10)
	if err := s.prepare(name); err != nil {
		return nil, errors.Join(err, s.discard(name))
	}
	group, err := newCgroup("task-"+name, limits{memory: spec.Memory, cpus: spec.CPUs, processes: spec.Processes})
	if err != nil {
		return nil, errors.Join(err, s.discard(name))
	}
	stopProxy, err := newProxy(publicaddr.Is).listen(socketOf(name))
	if err != nil {
		return nil, errors.Join(err, group.remove(), s.discard(name))
	}
	return &sandbox{s: s, spec: spec, name: name, group: group, stopProxy: stopProxy}, nil
}

func socketOf(name string) string {
	return filepath.Join(sockets, name+".sock")
}

func (s *Sandboxes) dir(name string, elem ...string) string {
	return filepath.Join(append([]string{s.cfg.Dir, name}, elem...)...)
}

func (s *Sandboxes) prepare(name string) error {
	dirs := []string{s.dir(name, "home"), s.dir(name, "tmp")}
	for i := range s.cfg.Caches {
		dirs = append(dirs, s.dir(name, "cache", strconv.Itoa(i), "upper"), s.dir(name, "cache", strconv.Itoa(i), "work"))
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("建沙箱的目录：%w", err)
		}
	}
	return nil
}

// discard 先改名再删，因为目录还叫任务号就表示这个沙箱没有删掉，RemoveLeftovers 会把它的任务上报为失败。
func (s *Sandboxes) discard(name string) error {
	removed := s.dir(name) + ".removed"
	// 上一次没有删干净的会挡住改名。
	s.removeTree(removed)
	switch err := os.Rename(s.dir(name), removed); {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("删沙箱的目录：%w", err)
	}
	s.removeTree(removed)
	return nil
}

func (s *Sandboxes) removeTree(dir string) {
	if err := rmtree.Remove(dir); err != nil {
		s.log.Error("沙箱的目录没有删干净，里面可能有凭证", "dir", dir, "error", err)
	}
}

func (s *Sandboxes) env(more ...string) []string {
	proxy := "http://" + proxyAddress
	env := append([]string{
		"HOME=" + home,
		"HTTP_PROXY=" + proxy, "HTTPS_PROXY=" + proxy, "NO_PROXY=localhost,127.0.0.1,::1",
		"http_proxy=" + proxy, "https_proxy=" + proxy, "no_proxy=localhost,127.0.0.1,::1",
		// Node.js 自带的 fetch 默认不看上面的变量。
		"NODE_USE_ENV_PROXY=1",
	}, s.cfg.Env...)
	return append(env, more...)
}

// --as-pid-1 让命令成为命名空间里的 1 号进程，所以给它发的信号由它自己处理，它退出时内核结束里面的其他进程。
// Go 和 Node.js 照 /sys/fs/cgroup 里的 CPU 上限决定并行数，看不到它就会按整台机器的核数来。
func isolation(group string) []string {
	return []string{
		"--unshare-user", "--disable-userns", "--unshare-ipc", "--unshare-pid", "--unshare-net", "--unshare-uts", "--unshare-cgroup",
		"--as-pid-1", "--hostname", "sandbox",
		"--ro-bind", "/usr", "/usr", "--ro-bind", "/etc", "/etc",
		"--symlink", "usr/bin", "/bin", "--symlink", "usr/sbin", "/sbin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
		"--proc", "/proc", "--dev", "/dev", "--ro-bind", filepath.Join(cgroupRoot, group), cgroupRoot,
	}
}

// 家目录和 /tmp 都在磁盘上，放在 tmpfs 上的话，编译和测试的临时文件会算进沙箱的内存。
func (s *Sandboxes) privateMounts(name string) []string {
	args := []string{"--bind", s.dir(name, "home"), home, "--bind", s.dir(name, "tmp"), "/tmp", "--ro-bind", socketOf(name), proxySocket}
	for i, cache := range s.cfg.Caches {
		dir := s.dir(name, "cache", strconv.Itoa(i))
		args = append(args, "--overlay-src", cache.Shared, "--overlay", filepath.Join(dir, "upper"), filepath.Join(dir, "work"), cache.Target)
	}
	return args
}

type sandbox struct {
	s       *Sandboxes
	spec    runner.SandboxSpec
	name    string
	group   cgroup
	process *process
	// 删除失败以后 Remove 会再调用一次，所以 stopProxy 要能重复调用。
	stopProxy func()
}

func (b *sandbox) Start() (runner.Stream, error) {
	args := append(isolation(filepath.Base(string(b.group))), b.s.privateMounts(b.name)...)
	args = append(args, "--bind", b.spec.WorkDir, "/workspace", "--bind", b.spec.Out, "/out")
	if b.spec.Repo != "" {
		args = append(args, "--ro-bind", b.spec.Repo, "/src")
	}
	for name, repo := range b.spec.References {
		args = append(args, "--ro-bind", repo, "/references/"+name)
	}
	if b.spec.Previous != "" {
		args = append(args, "--ro-bind", b.spec.Previous, "/previous")
	}
	args = append(args, "--remount-ro", "/", "--chdir", "/workspace", "--", "bash", "/etc/zefiro/task.sh")
	env := b.s.env(append([]string{
		"TASK_ID=" + b.name,
		"TASK_BASE=" + b.spec.Base,
		"TASK_TARGET=" + b.spec.Remote,
		"TASK_AUTHOR_NAME=" + b.spec.Author.Name,
		"TASK_AUTHOR_EMAIL=" + b.spec.Author.Email,
	}, b.spec.Env...)...)
	started, err := launch(b.group, append(args, b.spec.Command...), env, true)
	if err != nil {
		return nil, err
	}
	b.process = started
	return started, nil
}

func (b *sandbox) Interrupt(ctx context.Context) error {
	if err := b.process.interrupt(ctx); err != nil {
		return fmt.Errorf("给沙箱发 SIGINT：%w", err)
	}
	return nil
}

func (b *sandbox) Kill(context.Context) error {
	return b.group.kill()
}

func (b *sandbox) Wait(ctx context.Context) (runner.Exit, error) {
	exit, err := b.process.wait(ctx)
	if err != nil {
		return runner.Exit{}, fmt.Errorf("等沙箱退出：%w", err)
	}
	return exit, nil
}

func (b *sandbox) Remove(ctx context.Context) error {
	if b.process != nil {
		if err := b.group.kill(); err != nil {
			return err
		}
		if _, err := b.Wait(ctx); err != nil {
			return err
		}
	}
	b.stopProxy()
	return errors.Join(b.group.remove(), b.s.discard(b.name))
}

// 只有分支名来自任务，它作为位置参数传给 bash，不拼进脚本里。
// 分支已经存在时不取，因为同一个任务号只该存一次，已经存在说明任务号被重复用了，覆盖会悄悄换掉旧任务的提交。
// 对目录加锁，因为同一个目标的两个任务同时结束时，两个 git init 会抢着写同一份配置，后一个会失败。
// gc 不放到后台，否则 fetch 一结束沙箱就退出，后台的 gc 会被半路杀掉。
const storeScript = `exec 9</repo && flock 9 && git init --quiet --bare /repo && if git --git-dir=/repo rev-parse --quiet --verify "refs/heads/$1" >/dev/null; then echo "裸仓库里已经有分支 $1" >&2; exit 1; fi && git --git-dir=/repo -c transfer.fsckObjects=true -c gc.autoDetach=false -c maintenance.autoDetach=false fetch --quiet /bundle "refs/heads/$1:refs/heads/$1"`

func (b *sandbox) StoreCommits(ctx context.Context, repo string) error {
	if err := os.MkdirAll(repo, 0o755); err != nil {
		return fmt.Errorf("建裸仓库的目录：%w", err)
	}
	group := "git-" + b.name
	args := append(isolation(group),
		"--tmpfs", "/tmp", "--bind", repo, "/repo", "--ro-bind", b.bundle(), "/bundle", "--remount-ro", "/",
		"--", "bash", "-c", storeScript, "store", "task/"+b.name)
	if _, err := run(ctx, group, limits{memory: gitMemory, cpus: gitCPUs, processes: gitProcesses}, args, []string{"PATH=/usr/bin", "HOME=/tmp"}); err != nil {
		return fmt.Errorf("把 bundle 取进裸仓库：%w", err)
	}
	return nil
}

func run(ctx context.Context, name string, l limits, args, env []string) (output string, err error) {
	group, err := newCgroup(name, l)
	if err != nil {
		return "", err
	}
	defer func() { _ = group.remove() }()
	p, err := launch(group, args, env, false)
	if err != nil {
		return "", err
	}
	defer func() { _ = p.Close() }()
	defer context.AfterFunc(ctx, func() { _ = group.kill() })()
	var said []byte
	for {
		frame, err := p.Next()
		if err != nil {
			break
		}
		// 失败的原因一般写在最后，所以留最后的部分。
		said = append(said, frame.Data...)
		said = said[max(0, len(said)-maxOutput):]
	}
	// 有这么长时开头可能是切剩的半行，要去掉，否则半行里只剩半截的凭证 Runner 换不掉。
	if len(said) == maxOutput {
		_, said, _ = bytes.Cut(said, []byte("\n"))
	}
	waiting, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
	defer cancel()
	exit, err := p.wait(waiting)
	switch {
	case err != nil:
		return "", fmt.Errorf("等沙箱退出：%w", err)
	case ctx.Err() != nil:
		return "", ctx.Err()
	case exit.Code != 0:
		return "", fmt.Errorf("沙箱以 %d 退出：%s", exit.Code, strings.TrimSpace(string(said)))
	}
	return string(said), nil
}
