package bwrap

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/publicaddr"
	"github.com/DiheMoe/ZefiroBot/internal/lib/redact"
	"github.com/DiheMoe/ZefiroBot/internal/runner"
)

func (s *Sandboxes) Origin(ctx context.Context, gitDir string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "config", "--file", filepath.Join(gitDir, "config"), "--get", "remote.origin.url").Output()
	if err != nil {
		return "", errors.New("仓库没有 origin")
	}
	return strings.TrimSpace(string(out)), nil
}

// 用户名和密码由 git 从环境变量里取，不出现在命令行和地址里。
const pushScript = `socat -t 60 TCP-LISTEN:3128,bind=127.0.0.1,reuseaddr,fork UNIX-CONNECT:/run/zefiro/proxy.sock &
for _ in $(seq 100); do (: <>/dev/tcp/127.0.0.1/3128) 2>/dev/null && break; sleep 0.05; done
g() { git --git-dir=/repo -c credential.helper= -c credential.helper='!printf "username=%s\npassword=%s\n" "$GIT_USERNAME" "$GIT_PASSWORD"; :' "$@"; }
g ls-remote --symref "$1" HEAD && g push --quiet "$1" "refs/heads/$2:refs/heads/$3"`

var remoteHead = regexp.MustCompile(`(?m)^ref: refs/heads/(\S+)\tHEAD$`)

func (s *Sandboxes) Push(ctx context.Context, spec runner.PushSpec) (string, error) {
	return s.push(ctx, spec, publicaddr.Is)
}

func (s *Sandboxes) push(ctx context.Context, spec runner.PushSpec, allowed func(netip.Addr) bool) (defaultBranch string, err error) {
	name := "push-" + filepath.Base(spec.Branch)
	stopProxy, err := newProxy(allowed).listen(socketOf(name))
	if err != nil {
		return "", err
	}
	defer stopProxy()
	args := append(isolation(name),
		"--tmpfs", home, "--tmpfs", "/tmp", "--ro-bind", spec.Repo, "/repo", "--ro-bind", socketOf(name), proxySocket, "--remount-ro", "/",
		"--", "bash", "-c", pushScript, "push", spec.Address, spec.Branch, spec.RemoteBranch)
	env := s.env("GIT_USERNAME="+spec.Username, "GIT_PASSWORD="+spec.Password, "GIT_TERMINAL_PROMPT=0")
	out, err := run(ctx, name, limits{memory: gitMemory, cpus: gitCPUs, processes: gitProcesses}, args, env)
	if err != nil {
		return "", fmt.Errorf("推送到 %s：%s", spec.RemoteBranch, strings.ReplaceAll(err.Error(), spec.Password, redact.Hidden))
	}
	if head := remoteHead.FindStringSubmatch(out); head != nil {
		defaultBranch = head[1]
	}
	return defaultBranch, nil
}
