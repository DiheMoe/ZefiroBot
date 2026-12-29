package runner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/rmtree"
)

const (
	workDirRetention = 7 * 24 * time.Hour
	sweepEvery       = time.Hour
)

// 正在跑的任务用着自己的工作目录和它接着做的任务的工作目录，几个任务可能接着同一个任务做。
func (r *Runner) use(taskID int64) (done func()) {
	add := func(n int) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.inUse[taskID] += n
	}
	add(1)
	return func() { add(-1) }
}

func (r *Runner) isInUse(taskID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inUse[taskID] > 0
}

// markEnded 把任务目录的修改时间改成现在，sweep 从这个时间算起。
// 沙箱里看不到任务目录本身，所以编码代理改不了它的修改时间。
func (r *Runner) markEnded(taskID int64) {
	now := time.Now()
	if err := os.Chtimes(r.taskDir(taskID), now, now); err != nil {
		r.log.Warn("记下任务结束的时间失败", "task", taskID, "error", err)
	}
}

func (r *Runner) keepSweeping(ctx context.Context) {
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	for {
		r.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// 只删工作目录，因为任务目录里没提交的改动和没能存进裸仓库的提交没有别的副本，要一直留着。
// 编码代理等回答的时间没有上限，一个任务可能跑得比 workDirRetention 还久，所以正在用的要跳过。
func (r *Runner) sweep(ctx context.Context) {
	tasks, err := os.ReadDir(filepath.Join(r.cfg.DataDir, "tasks"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.log.WarnContext(ctx, "找过期的工作目录失败", "error", err)
		return
	}
	for _, task := range tasks {
		taskID, err := strconv.ParseInt(task.Name(), 10, 64)
		if err != nil || r.isInUse(taskID) {
			continue
		}
		info, err := task.Info()
		if err != nil || time.Since(info.ModTime()) < workDirRetention {
			continue
		}
		workspace := r.workDir(taskID)
		if _, err := os.Lstat(workspace); err != nil {
			continue
		}
		if err := rmtree.Remove(workspace); err != nil {
			r.log.WarnContext(ctx, "删除过期的工作目录失败", "task", taskID, "error", err)
			continue
		}
		r.log.InfoContext(ctx, "过期的工作目录已经删掉", "task", taskID)
	}
}
