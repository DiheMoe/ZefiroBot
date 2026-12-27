package bwrap

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	cgroupRoot = "/sys/fs/cgroup"
	cpuPeriod  = 100_000
	emptyPoll  = 20 * time.Millisecond
)

type limits struct {
	memory    int64
	cpus      int
	processes int64
}

// 有进程的 cgroup 不能给子 cgroup 开启控制器，所以先把容器里已有的进程都挪进 runner 这个子 cgroup。
func delegateCgroup() error {
	own := filepath.Join(cgroupRoot, "runner")
	if err := os.Mkdir(own, 0o755); err != nil {
		return fmt.Errorf("建 cgroup：%w", err)
	}
	pids, err := os.ReadFile(filepath.Join(cgroupRoot, "cgroup.procs"))
	if err != nil {
		return fmt.Errorf("读 cgroup 里的进程：%w", err)
	}
	for _, pid := range strings.Fields(string(pids)) {
		// 进程可能在读到它以后退出了。
		if err := writeCgroupFile(own, "cgroup.procs", pid); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
	}
	return writeCgroupFile(cgroupRoot, "cgroup.subtree_control", "+cpu +memory +pids")
}

func writeCgroupFile(cgroup, file, value string) error {
	if err := os.WriteFile(filepath.Join(cgroup, file), []byte(value), 0o644); err != nil {
		return fmt.Errorf("设置 cgroup：%w", err)
	}
	return nil
}

type cgroup string

func newCgroup(name string, l limits) (cgroup, error) {
	dir := filepath.Join(cgroupRoot, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", fmt.Errorf("建 cgroup：%w", err)
	}
	err := errors.Join(
		writeCgroupFile(dir, "memory.max", strconv.FormatInt(l.memory, 10)),
		writeCgroupFile(dir, "memory.swap.max", "0"),
		writeCgroupFile(dir, "pids.max", strconv.FormatInt(l.processes, 10)),
		writeCgroupFile(dir, "cpu.max", fmt.Sprintf("%d %d", l.cpus*cpuPeriod, cpuPeriod)),
	)
	if err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	return cgroup(dir), nil
}

func (c cgroup) kill() error {
	if err := writeCgroupFile(string(c), "cgroup.kill", "1"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (c cgroup) waitEmpty() {
	for {
		events, err := os.ReadFile(filepath.Join(string(c), "cgroup.events"))
		if errors.Is(err, fs.ErrNotExist) || bytes.Contains(events, []byte("populated 0")) {
			return
		}
		time.Sleep(emptyPoll)
	}
}

func (c cgroup) outOfMemory() bool {
	events, _ := os.ReadFile(filepath.Join(string(c), "memory.events"))
	for line := range strings.Lines(string(events)) {
		if count, ok := strings.CutPrefix(line, "oom_kill "); ok {
			return strings.TrimSpace(count) != "0"
		}
	}
	return false
}

func (c cgroup) remove() error {
	if err := os.Remove(string(c)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("删 cgroup：%w", err)
	}
	return nil
}
