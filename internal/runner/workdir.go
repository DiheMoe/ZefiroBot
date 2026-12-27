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

func (r *Runner) setRunning(taskID int64, running bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if running {
		r.running[taskID] = true
	} else {
		delete(r.running, taskID)
	}
}

func (r *Runner) isRunning(taskID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running[taskID]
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
// 编码代理等回答的时间没有上限，一个任务可能跑得比 workDirRetention 还久，所以正在跑的要跳过。
func (r *Runner) sweep(ctx context.Context) {
	tasks, err := os.ReadDir(filepath.Join(r.cfg.DataDir, "tasks"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.log.WarnContext(ctx, "找过期的工作目录失败", "error", err)
		return
	}
	for _, task := range tasks {
		taskID, err := strconv.ParseInt(task.Name(), 10, 64)
		if err != nil || r.isRunning(taskID) {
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
