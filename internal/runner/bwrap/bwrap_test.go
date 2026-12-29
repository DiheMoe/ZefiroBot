package bwrap

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/runner"
)

func create(t *testing.T, taskID int64, script string) (runner.Sandbox, runner.SandboxSpec) {
	t.Helper()
	spec := runner.SandboxSpec{
		TaskID:    taskID,
		WorkDir:   t.TempDir(),
		Out:       t.TempDir(),
		Command:   []string{"bash", "-c", script},
		Env:       []string{"AGENT_TOKEN=secret"},
		Memory:    128 << 20,
		CPUs:      2,
		Processes: 64,
	}
	b, err := sandboxes.Create(spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.Remove(context.Background()); err != nil {
			t.Errorf("Remove = %v", err)
		}
	})
	return b, spec
}

func start(t *testing.T, b runner.Sandbox) runner.Stream {
	t.Helper()
	stream, err := b.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	return stream
}

func readUntil(t *testing.T, stream runner.Stream, want string) string {
	t.Helper()
	var stdout, stderr strings.Builder
	for want == "" || !strings.Contains(stdout.String(), want) {
		frame, err := stream.Next()
		if errors.Is(err, io.EOF) && want == "" {
			break
		}
		if err != nil {
			t.Fatalf("stdout = %q, stderr = %q, %v, want %q", stdout.String(), stderr.String(), err, want)
		}
		if frame.Stderr {
			stderr.Write(frame.Data)
		} else {
			stdout.Write(frame.Data)
		}
	}
	return stdout.String()
}

func exitOf(t *testing.T, b runner.Sandbox) runner.Exit {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exit, err := b.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return exit
}

func processes(t *testing.T, b runner.Sandbox) []int {
	t.Helper()
	listed, err := os.ReadFile(filepath.Join(string(b.(*sandbox).group), "cgroup.procs"))
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, field := range strings.Fields(string(listed)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, pid)
	}
	return pids
}

func TestASandboxHasNoPrivilegesAndSeesNeitherTheRunnerNorOtherSandboxes(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	other, otherSpec := create(t, 1, `echo other >/workspace/other.txt; echo other >/home/dev/.cache/demo/other.txt; echo changed >/home/dev/.cache/demo/shared.txt; cat /home/dev/.cache/demo/*; echo ready; sleep 60`)
	if own := readUntil(t, start(t, other), "ready"); own != "other\nchanged\nready\n" {
		t.Fatalf("the first sandbox read %q from its cache, want what it wrote itself", own)
	}

	b, _ := create(t, 2, `
grep -E '^(CapEff|CapBnd|NoNewPrivs|Seccomp):' /proc/self/status | tr -d '\t'
unshare --user true 2>/dev/null || echo "no user namespace"
[ -e /proc/self/fd/`+statusFD+` ] || echo "no way to forge its exit code"
cat /sys/fs/cgroup/{memory.max,memory.swap.max,pids.max,cpu.max}
echo 1 2>/dev/null >/sys/fs/cgroup/memory.max || echo "limits are read-only"
touch /x /usr/x /etc/x 2>/dev/null || echo "system is read-only"
ls /sys/class/net 2>/dev/null; grep -c : /proc/net/dev
(: <>/dev/tcp/127.0.0.1/`+strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)+`) 2>/dev/null || echo "runner is out of reach"
ls -d /data /proc/[0-9]*/cwd | wc -l | xargs test 8 -ge && echo "only its own processes"
ls -d /data `+otherSpec.WorkDir+` 2>/dev/null
ls /workspace; cat /home/dev/.cache/demo/*
env | grep -c TOKEN; echo "$AGENT_TOKEN"
exec 3<>/dev/tcp/127.0.0.1/3128; printf 'CONNECT `+listener.Addr().String()+` HTTP/1.1\r\nHost: x\r\n\r\n' >&3; head -n 1 <&3 | tr -d '\r'`)
	got := readUntil(t, start(t, b), "")
	want := `CapBnd:0000000000000000
CapEff:0000000000000000
NoNewPrivs:1
Seccomp:2
no user namespace
no way to forge its exit code
134217728
0
64
200000 100000
limits are read-only
system is read-only
1
runner is out of reach
only its own processes
files
repo
site
shared
1
secret
HTTP/1.1 403 Forbidden
`
	sorted := func(s string) []string { return slices.Sorted(strings.Lines(s)) }
	if !slices.Equal(sorted(got), sorted(want)) {
		t.Fatalf("the sandbox saw\n%s\nwant\n%s", got, want)
	}
	if exit := exitOf(t, b); exit != (runner.Exit{Ending: runner.Finished}) {
		t.Fatalf("exit = %+v, want it finished", exit)
	}
}

func TestASandboxOverItsMemoryLimitIsKilledAndOnlyThatOneSaysSo(t *testing.T) {
	other, _ := create(t, 1, `echo ready; read -r line; echo "$line"`)
	stream := start(t, other)
	readUntil(t, stream, "ready")
	b, _ := create(t, 2, `x=$(head -c 300M /dev/zero | tr '\0' x); echo "${#x}"`)
	if out := readUntil(t, start(t, b), ""); out != "" {
		t.Fatalf("the sandbox filled %s bytes, want it killed", out)
	}
	if exit := exitOf(t, b); !exit.OutOfMemory || exit.Ending == runner.Finished {
		t.Fatalf("exit = %+v, want it out of memory", exit)
	}
	if _, err := stream.Write([]byte("still here\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, stream, "still here")
	if exit := exitOf(t, other); exit != (runner.Exit{Ending: runner.Finished}) {
		t.Fatalf("exit of the other sandbox = %+v, want it finished", exit)
	}
}

func TestAnInterruptedSandboxStillPacksItsWorkAndAKilledOneLeavesNoProcess(t *testing.T) {
	// 后台的 sleep 换了会话和进程组，只给编码代理发信号结束不了它。
	// 用 wait 等，因为 bash 5.2 等前台命令时收到 SIGINT，偶尔会空转，不再退出。
	const script = `setsid sleep 300 & trap 'echo draft >draft.txt; exit 0' INT; echo ready; wait`
	interrupted, spec := create(t, 1, script)
	readUntil(t, start(t, interrupted), "ready")
	if err := interrupted.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	if exit := exitOf(t, interrupted); exit != (runner.Exit{Ending: runner.Finished}) {
		t.Fatalf("exit after an interrupt = %+v, want it finished", exit)
	}
	if patch, err := os.ReadFile(filepath.Join(spec.Out, "uncommitted.patch")); err != nil || !strings.Contains(string(patch), "draft.txt") {
		t.Fatalf("patch after an interrupt = %q, %v, want the draft in it", patch, err)
	}

	killed, _ := create(t, 2, script)
	readUntil(t, start(t, killed), "ready")
	if err := killed.Kill(t.Context()); err != nil {
		t.Fatal(err)
	}
	// 内存超限时内核可能只杀掉外面的 bwrap。
	orphaned, _ := create(t, 3, script)
	readUntil(t, start(t, orphaned), "ready")
	for _, pid := range processes(t, orphaned) {
		if name, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm")); err == nil && string(name) == "bwrap\n" {
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, b := range []runner.Sandbox{killed, orphaned} {
		if exit := exitOf(t, b); exit != (runner.Exit{Ending: runner.NotSaved, Code: 137}) {
			t.Fatalf("exit after a kill = %+v, want it not saved", exit)
		}
	}
	for _, b := range []runner.Sandbox{interrupted, killed, orphaned} {
		if left := processes(t, b); len(left) != 0 {
			t.Fatalf("processes left = %v, want none", left)
		}
	}
}

func TestLeftoversNameTheirTasksAndAFailedRemovalDoesNotNameItAgain(t *testing.T) {
	for _, name := range []string{"7", "8.removed", "check"} {
		if err := sandboxes.prepare(name); err != nil {
			t.Fatal(err)
		}
	}
	if tasks, err := sandboxes.RemoveLeftovers(); err != nil || !slices.Equal(tasks, []int64{7}) {
		t.Fatalf("RemoveLeftovers = %v, %v, want only the sandbox that was never removed", tasks, err)
	}
	if left, err := os.ReadDir(sandboxes.cfg.Dir); err != nil || len(left) != 0 {
		t.Fatalf("directories left = %v, %v, want none", left, err)
	}
}

func TestASandboxThatBwrapCannotBuildIsNotTakenForACodingAgentThatFailed(t *testing.T) {
	b, spec := create(t, 1, `true`)
	if err := os.Remove(spec.WorkDir); err != nil {
		t.Fatal(err)
	}
	stream := start(t, b)
	for {
		if _, err := stream.Next(); err != nil {
			break
		}
	}
	if exit := exitOf(t, b); exit.Ending != runner.NotPrepared {
		t.Fatalf("exit = %+v, want it not prepared", exit)
	}
}
