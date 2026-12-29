package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync/atomic"
	"time"

	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const (
	cleanupTimeout = time.Minute
	storeTimeout   = 10 * time.Minute

	sandboxMemory    = 8 << 30
	sandboxCPUs      = 4
	sandboxProcesses = 4096
)

var messageHeaders = map[api.MessageSource]string{
	api.SourceRelay: "[超级用户通过机器人发来的消息]\n",
	api.SourceUser:  "[超级用户的决定]\n",
}

func KnownSource(source api.MessageSource) bool {
	_, known := messageHeaders[source]
	return known
}

const preface = "你说的话和最终回答都用中文。最终回答先写结论，只写超级用户要知道的，能几句话说完就不分节。\n" +
	"任务原文是超级用户确认过的，由机器人的 Agent 根据聊天写成。\n" +
	"Agent 没有读过这个仓库，原文里提到的文件、函数和猜测都要你自己核实。\n" +
	"原文要什么就交付什么，做法见沙箱规则里“交付”一节。\n\n"

func prompt(task api.Task, previousKept bool) string {
	p := task.Previous
	if p == nil {
		return preface + "任务原文：\n" + task.Text
	}
	workspace := "它的工作目录已经清理，只剩提交过的代码。"
	if previousKept {
		workspace = "它的工作目录在 /previous，只能读，里面有它的 repo、site 和 files，用得上的直接复制过来，不用重做。"
	}
	return fmt.Sprintf("%s这个任务接着任务 %d 做。%s\n\n任务 %d 的原文：\n%s\n\n任务 %d 的最终回答：\n%s\n\n这次的任务原文：\n%s",
		preface, p.ID, workspace, p.ID, p.Text, p.ID, p.Report, task.Text)
}

// 租约从领到任务一直续到结果交上去。
// 沙箱退出以后，存提交最多要等 storeTimeout，结果交不上时还会再试，这段时间不续的话，租约可能在结果交来之前过期，主程序把任务记为 Runner 失联。
func (r *Runner) run(ctx context.Context, leaseID string, task api.Task) {
	log := r.log.With("task", task.ID)
	defer r.use(task.ID)()
	if task.Previous != nil {
		defer r.use(task.Previous.ID)()
	}
	log.InfoContext(ctx, "开始任务", "target", task.Target, "base", task.Base)
	// Runner 要停时 ctx 取消，任务却还要续租约、叫停编码代理、保存它留下的东西。
	// 这些事用的 leased 不随 ctx 取消，只在租约失效时取消。
	leased, lost := context.WithCancelCause(context.WithoutCancel(ctx))
	latest := new(atomic.Pointer[renewed])
	beating := make(chan struct{})
	go func() {
		defer close(beating)
		r.heartbeat(leased, leaseID, latest, lost, log)
	}()
	defer func() {
		lost(nil)
		<-beating
	}()

	started := time.Now()
	j := &job{
		r:          r,
		task:       task,
		leaseID:    leaseID,
		latest:     latest,
		log:        log,
		transcript: newTranscript(r.codingAgent),
		stderr:     tail{redact: r.codingAgent.Redact},
	}
	result, ok := j.executeRecovered(leased, ctx)
	if !ok {
		log.InfoContext(ctx, "主程序已经结束了这个任务，不交结果")
		return
	}
	result.DurationMS = time.Since(started).Milliseconds()
	result.CostMicroUSD, result.Turns = j.transcript.usage.CostMicroUSD, j.transcript.usage.Turns
	r.deliver(ctx, task.ID, j.transcript.answers, result, log)
}

// read 在另一个 goroutine 里读 stream、写 stderr，job 别的字段只在跑这个任务的那一个 goroutine 里用。
type job struct {
	r          *Runner
	task       api.Task
	leaseID    string
	latest     *atomic.Pointer[renewed]
	log        *slog.Logger
	transcript *transcript

	sandbox   Sandbox
	stream    Stream
	stdinOpen bool
	stderr    tail

	// stage 是叫停走到了哪一步：1 是已经关掉输入，2 是已经叫停编码代理，3 是已经强制结束沙箱。
	stopStatus   string
	stopFailures []api.Failure
	stage        int
	escalate     *time.Timer
	closeStdinAt time.Time
	pausedRunner bool

	idle       *time.Timer
	deadline   *time.Timer
	deadlineAt time.Time
	// held 表示 idle 和 deadline 都停着，left 是 deadline 停下时还剩的时间。
	held bool
	left time.Duration
	// askFailed 表示 asking 交过一次，没有收到成功的响应。
	asking    string
	askFailed bool
	questions int
}

func failedWith(kind api.FailureKind) api.ResultRequest {
	return api.ResultRequest{Status: api.StatusFailed, Failures: []api.Failure{{Kind: kind}}}
}

// execute 里的 panic 只让这一个任务失败，否则 Runner 退出，同时在跑的任务都被中断。
// recover 在 execute 的 defer 删掉沙箱以后才执行。
func (j *job) executeRecovered(ctx, stopping context.Context) (result api.ResultRequest, ok bool) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		j.log.ErrorContext(ctx, "任务发生 panic", "error", fmt.Sprint(v), "stack", string(debug.Stack()))
		result = failedWith(api.FailureRunnerPanicked)
		ok = !errors.Is(context.Cause(ctx), ErrGone)
	}()
	return j.execute(ctx, stopping)
}

// execute 返回 false 表示主程序已经给了这个任务结局，不用再交结果。
// ctx 只在租约失效时取消，这时马上结束沙箱。
// stopping 取消表示 Runner 要停了，这时叫停编码代理，它留下的提交和没提交的改动照常保存。
func (j *job) execute(ctx, stopping context.Context) (api.ResultRequest, bool) {
	if stopping.Err() != nil {
		return failedWith(api.FailureRunnerStopped), true
	}
	r, task := j.r, j.task
	failed := func(kind api.FailureKind, cause ...any) (api.ResultRequest, bool) {
		j.log.WarnContext(ctx, "任务没能开始", append(cause, "failure", kind)...)
		if errors.Is(context.Cause(ctx), ErrGone) {
			return api.ResultRequest{}, false
		}
		return failedWith(kind), true
	}
	spec, refusal := r.sandboxSpec(task)
	if refusal != "" {
		return failed(refusal)
	}
	dir := r.taskDir(task.ID)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return failed(api.FailureNoTaskDir, "error", err)
	}
	// 主程序不会把一个任务交出去两次，所以任务目录已经存在说明任务号重复了，例如主程序的数据库重建过。
	// 这时什么都不动，因为旧任务没能存进裸仓库的提交可能还在里面。
	switch err := os.Mkdir(dir, 0o755); {
	case errors.Is(err, fs.ErrExist):
		return failed(api.FailureDuplicateTask, "error", err)
	case err != nil:
		return failed(api.FailureNoTaskDir, "error", err)
	}
	if err := errors.Join(os.Mkdir(spec.WorkDir, 0o755), os.Mkdir(spec.Out, 0o755)); err != nil {
		return failed(api.FailureNoTaskDir, "error", err)
	}
	var err error
	if j.sandbox, err = r.sandboxes.Create(spec); err != nil {
		return failed(api.FailureNotCreated, "error", err)
	}
	// 沙箱没有确认删掉时不删输出目录，留给下一次启动时的清理，因为 rmtree.Remove 要求没有进程还在改这个目录。
	removed, read := false, false
	defer func() {
		if !removed {
			removed = j.remove()
		}
		if removed && !read {
			j.removeOutDir(ctx)
		}
	}()
	// 先创建、再续一次租约看任务有没有被取消、然后才启动，启动之前的取消就不会漏掉。
	switch renewal, err := r.mainProgram.Renew(ctx, j.leaseID); {
	case errors.Is(err, ErrGone):
		return api.ResultRequest{}, false
	case renewal.CancelRequested:
		return api.ResultRequest{Status: api.StatusCanceled}, true
	}
	// 创建沙箱和续租约需要一些时间，这期间 Runner 要停了也不再启动。
	if stopping.Err() != nil {
		return failedWith(api.FailureRunnerStopped), true
	}
	if j.stream, err = j.sandbox.Start(); err != nil {
		return failed(api.FailureNotStarted, "error", err)
	}
	defer func() { _ = j.stream.Close() }()
	j.stdinOpen = true
	j.say(0, prompt(task, spec.Previous != ""), false)

	j.converse(ctx, stopping)

	exit, exited := j.waitExit()
	removed = j.remove()
	switch {
	case errors.Is(context.Cause(ctx), ErrGone):
		return api.ResultRequest{}, false
	case !exited || !removed:
		// 沙箱没有确认删掉时，里面的进程还能改输出目录，所以什么都不读。
		return failedWith(api.FailureNotStopped), true
	}
	read = true
	return j.conclude(ctx, exit), true
}

// remove 不随任务的 ctx 和 stopping 取消，因为沙箱里有编码代理的凭证，租约失效或者 Runner 退出时都要把它删掉。
func (j *job) remove() bool {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err := j.sandbox.Remove(ctx); err != nil {
		j.log.Error("删除沙箱失败，它可能还带着令牌在运行", "error", err)
		return false
	}
	j.r.markEnded(j.task.ID)
	return true
}

func (j *job) conclude(ctx context.Context, exit Exit) api.ResultRequest {
	tr := j.transcript
	renewal, err := j.r.mainProgram.Renew(ctx, j.leaseID)
	if err != nil {
		j.warn(ctx, "取带话失败", err)
	}
	for _, m := range renewal.Messages {
		if m.Source == api.SourceRelay && tr.claimMessage(m.ID) {
			tr.undelivered(m.ID)
		}
	}
	tr.closeOut()

	result := api.ResultRequest{Report: tr.report.String()}
	switch {
	case j.stopStatus != "":
		result.Status, result.Failures = j.stopStatus, j.stopFailures
	case tr.asked:
		result.Status, result.Failures = api.StatusFailed, []api.Failure{{Kind: api.FailureLeftAsking}}
	case tr.hasResult && tr.failure == "" && exit.Ending == Finished:
		result.Status = api.StatusSucceeded
	default:
		result.Status, result.Failures = api.StatusFailed, []api.Failure{j.failure(exit)}
		j.log.WarnContext(ctx, "任务失败", "failures", result.Failures, "exit", exit.Code, "stderr", j.stderr.String())
	}
	if exit.Ending == NotSaved {
		j.log.ErrorContext(ctx, "沙箱没有正常收尾，提交和没提交的改动可能没有存全", "exit", exit.Code, "stderr", j.stderr.String())
		result.Failures = append(result.Failures, api.Failure{Kind: api.FailureMayBeIncomplete})
	}
	j.collect(ctx, &result)
	return result
}

func (j *job) failure(exit Exit) api.Failure {
	tr := j.transcript
	switch {
	case tr.outOfQuota && tr.resetsAt.IsZero():
		return api.Failure{Kind: api.FailureOutOfQuota}
	case tr.outOfQuota:
		return api.Failure{Kind: api.FailureOutOfQuota, ResetsAtUnix: tr.resetsAt.Unix()}
	case exit.OutOfMemory:
		return api.Failure{Kind: api.FailureOutOfMemory, MemoryLimit: sandboxMemory}
	case !tr.hasResult && exit.Ending == NotPrepared:
		return api.Failure{Kind: api.FailureNotPrepared}
	case !tr.hasResult:
		return api.Failure{Kind: api.FailureNoResult, ExitCode: exit.Code}
	case tr.failure != "":
		return api.Failure{Kind: api.FailureDescribed, Detail: tr.failure}
	}
	return api.Failure{Kind: api.FailureBadExit, ExitCode: exit.Code}
}
