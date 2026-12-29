package task

import (
	"strconv"
	"strings"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/timezone"
)

type FailureKind string

const (
	FailureDescribed        FailureKind = "described"
	FailureOutOfQuota       FailureKind = "out_of_quota"
	FailureOutOfMemory      FailureKind = "out_of_memory"
	FailureIdle             FailureKind = "idle"
	FailureTooLong          FailureKind = "too_long"
	FailureLeftAsking       FailureKind = "left_asking"
	FailureNoResult         FailureKind = "no_result"
	FailureBadExit          FailureKind = "bad_exit"
	FailureNoRepo           FailureKind = "no_repo"
	FailureNoBase           FailureKind = "no_base"
	FailureBadTarget        FailureKind = "bad_target"
	FailureBadBase          FailureKind = "bad_base"
	FailureDuplicateTask    FailureKind = "duplicate_task"
	FailureNoTaskDir        FailureKind = "no_task_dir"
	FailureNotCreated       FailureKind = "not_created"
	FailureNotStarted       FailureKind = "not_started"
	FailureNotPrepared      FailureKind = "not_prepared"
	FailureNotStopped       FailureKind = "not_stopped"
	FailureUnknownKind      FailureKind = "unknown_kind"
	FailureUnknownSource    FailureKind = "unknown_source"
	FailureRunnerStopped    FailureKind = "runner_stopped"
	FailureRunnerRestarted  FailureKind = "runner_restarted"
	FailureRunnerPanicked   FailureKind = "runner_panicked"
	FailureRunnerLost       FailureKind = "runner_lost"
	FailureNotPublished     FailureKind = "not_published"
	FailureNotDelivered     FailureKind = "not_delivered"
	FailureMayBeIncomplete  FailureKind = "may_be_incomplete"
	FailurePatchNotSaved    FailureKind = "patch_not_saved"
	FailureCommitsNotStored FailureKind = "commits_not_stored"
)

// MemoryLimit 的单位是字节。
// ResetsAt 为零值表示不知道什么时候恢复。
type Failure struct {
	Kind        FailureKind
	Detail      string
	ResetsAt    time.Time
	MemoryLimit int64
	Limit       time.Duration
	ExitCode    int
	Path        string
}

var failureTexts = map[FailureKind]string{
	FailureDescribed:        "{detail}",
	FailureOutOfQuota:       "编码代理额度已用尽{resets}",
	FailureOutOfMemory:      "沙箱内存超过 {memory} GB 上限",
	FailureIdle:             "编码代理超过 {limit} 没有活动",
	FailureTooLong:          "任务运行超过 {limit}，已终止",
	FailureLeftAsking:       "编码代理提问后未等到回答就已退出",
	FailureNoResult:         "编码代理未返回结果就已退出，沙箱退出码为 {exit}",
	FailureBadExit:          "编码代理已返回结果，但沙箱退出码为 {exit}",
	FailureNoRepo:           "Runner 未登记任务的目标仓库",
	FailureNoBase:           "Runner 上没有任务的基准分支",
	FailureBadTarget:        "任务的目标不是合法的 https 地址",
	FailureBadBase:          "任务的基准分支不是 task/<任务号> 格式",
	FailureDuplicateTask:    "任务号重复，Runner 数据目录中已有同一个任务号的结果",
	FailureNoTaskDir:        "创建任务目录失败",
	FailureNotCreated:       "创建沙箱失败",
	FailureNotStarted:       "启动沙箱失败",
	FailureNotPrepared:      "沙箱准备代码失败，原因见 Runner 日志",
	FailureNotStopped:       "沙箱未正常退出，未读取结果",
	FailureUnknownKind:      "Runner 版本过旧，任务未执行",
	FailureUnknownSource:    "Runner 版本过旧，不认识一条消息的来源，任务中断",
	FailureRunnerStopped:    "Runner 停止，任务中断",
	FailureRunnerRestarted:  "Runner 重启，任务中断",
	FailureRunnerPanicked:   "Runner 内部错误，任务中断，原因见 Runner 日志",
	FailureRunnerLost:       "Runner 失联，任务租约已过期",
	FailureNotPublished:     "网页未发布：{detail}",
	FailureNotDelivered:     "文件未交付：{detail}",
	FailureMayBeIncomplete:  "沙箱未正常收尾，提交和未提交的改动可能未完整保存",
	FailurePatchNotSaved:    "未提交的改动保存失败，补丁保留在 Runner 数据目录的 {path} 中",
	FailureCommitsNotStored: "提交保存到裸仓库失败，bundle 保留在 Runner 数据目录的 {path} 中",
}

func (f Failure) text() string {
	resets := ""
	if !f.ResetsAt.IsZero() {
		resets = "，北京时间 " + f.ResetsAt.In(timezone.Beijing).Format("2006-01-02 15:04") + " 后恢复"
	}
	return strings.NewReplacer(
		"{detail}", f.Detail,
		"{resets}", resets,
		"{memory}", strconv.FormatInt(f.MemoryLimit>>30, 10),
		"{limit}", formatExactDuration(f.Limit),
		"{exit}", strconv.Itoa(f.ExitCode),
		"{path}", f.Path,
	).Replace(failureTexts[f.Kind])
}

func (r Result) FailureText() string {
	texts := make([]string, len(r.Failures))
	for i, f := range r.Failures {
		texts[i] = f.text()
	}
	return strings.Join(texts, "。")
}

func sameFailure(a, b Failure) bool {
	sameReset := a.ResetsAt.Equal(b.ResetsAt)
	a.ResetsAt, b.ResetsAt = time.Time{}, time.Time{}
	return sameReset && a == b
}
