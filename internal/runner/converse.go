package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"

	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const (
	syncEvery = 5 * time.Second
	stopGrace = 30 * time.Second
	// 编码代理被叫停以后，沙箱才开始存它的提交，存下的提交带着完整的历史，所以强制结束沙箱要等这么久。
	saveCommitsGrace = time.Minute
	killGrace        = 10 * time.Second
	closeStdinGrace  = time.Minute
	exitGrace        = 30 * time.Second
	maxLine          = 16 << 20
	maxQuestions     = 10

	runnerHeader      = "[Runner 的回答]\n"
	cancelText        = "超级用户取消了这个任务。现在就停下，不要再调用工具，用一两句话说明做到了哪一步。"
	timeoutText       = "这个任务超过了时间上限。现在就停下，不要再调用工具，用一两句话说明做到了哪一步。"
	stoppingText      = "Runner 要停了。现在就停下，不要再调用工具，用一两句话说明做到了哪一步。"
	unknownSourceText = "Runner 收到一条不认识来源的消息，只能结束这个任务。现在就停下，不要再调用工具，用一两句话说明做到了哪一步。"
	noMoreQuestions   = "提问的次数用完了，按你的推荐做，并在报告里写明。"
	notPassedOn       = "问题没能交给主程序，按你的推荐做，并在报告里写明。"
)

func (j *job) converse(ctx, stopping context.Context) {
	lines := make(chan []byte, 4)
	go j.read(lines)
	// 只有 panic 会让 converse 在 lines 关掉之前返回，这时 read 可能堵在往 lines 里放的那一行上，永远不退出。
	// 所以另起一个 goroutine 取走剩下的行，execute 随后关掉沙箱的流，read 就会退出。
	defer func() {
		go func() {
			for range lines {
			}
		}()
	}()

	sync := time.NewTicker(syncEvery)
	defer sync.Stop()
	// Runner 要停时 syncing 跟着取消，正在进行的同步马上中断，否则主程序挂着不回时，叫停要等同步做完。
	syncing, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(stopping, cancel)()
	j.idle = time.NewTimer(j.r.cfg.IdleTimeout)
	defer j.idle.Stop()
	j.deadlineAt = time.Now().Add(j.r.cfg.MaxDuration)
	j.deadline = time.NewTimer(j.r.cfg.MaxDuration)
	defer j.deadline.Stop()
	j.escalate = time.NewTimer(time.Hour)
	j.escalate.Stop()
	defer j.escalate.Stop()
	defer func() {
		if j.held {
			j.r.busy.Add(1)
		}
	}()
	done, halt := ctx.Done(), stopping.Done()

	for {
		select {
		case line, ok := <-lines:
			if !ok {
				return
			}
			if j.transcript.line(line) {
				if !j.held {
					j.idle.Reset(j.r.cfg.IdleTimeout)
				}
				j.afterOutput()
			}
		case <-sync.C:
			j.sync(syncing)
		case <-j.idle.C:
			j.stop(api.StatusTimedOut, []api.Failure{{Kind: api.FailureIdle, LimitMS: j.r.cfg.IdleTimeout.Milliseconds()}}, timeoutText)
		case <-j.deadline.C:
			j.stop(api.StatusTimedOut, []api.Failure{{Kind: api.FailureTooLong, LimitMS: j.r.cfg.MaxDuration.Milliseconds()}}, timeoutText)
		case <-j.escalate.C:
			j.escalateStop()
		case <-halt:
			halt = nil
			j.stop(api.StatusFailed, []api.Failure{{Kind: api.FailureRunnerStopped}}, stoppingText)
		case <-done:
			// 租约已经失效。
			// 沙箱里有编码代理的凭证，不等编码代理自己收尾。
			done = nil
			j.stopSandbox(j.sandbox.Kill)
			_ = j.stream.Close()
		}
		j.yieldWhileWaiting()
	}
}

// 问题交给了主程序才停住计时、让出名额，因为交不上去的问题没有人会回答，要由空闲超时结束任务。
func (j *job) yieldWhileWaiting() {
	waiting := j.stdinOpen && j.asking == "" && j.transcript.waiting()
	switch {
	case waiting && !j.held:
		j.held = true
		j.r.busy.Add(-1)
		j.left = time.Until(j.deadlineAt)
		j.idle.Stop()
		j.deadline.Stop()
	case !waiting && j.held:
		j.held = false
		j.r.busy.Add(1)
		j.deadlineAt = time.Now().Add(j.left)
		j.idle.Reset(j.r.cfg.IdleTimeout)
		j.deadline.Reset(j.left)
	}
}

// 超过 maxLine 的一行整行丢掉，这样一条巨大的工具结果不会占满内存。
func (j *job) read(lines chan<- []byte) {
	defer close(lines)
	var pending []byte
	skipping := false
	for {
		frame, err := j.stream.Next()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				j.log.Warn("读沙箱的输出时断开了", "error", err)
			}
			return
		}
		if frame.Stderr {
			j.stderr.add(frame.Data)
			continue
		}
		data := frame.Data
		for {
			end := bytes.IndexByte(data, '\n')
			if end < 0 {
				break
			}
			if !skipping && len(pending)+end <= maxLine {
				lines <- append(pending, data[:end]...)
			}
			pending, skipping, data = nil, false, data[end+1:]
		}
		if skipping {
			continue
		}
		if pending = append(pending, data...); len(pending) > maxLine {
			pending, skipping = nil, true
		}
	}
}

func (j *job) say(messageID int64, text string, urgent bool) {
	if j.stdinOpen {
		_, err := j.stream.Write(j.r.codingAgent.Line(text, urgent))
		if err == nil {
			j.transcript.recordInput(messageID, text)
			return
		}
		j.log.Warn("写给编码代理失败", "error", err)
		j.closeStdin()
	}
	if messageID != 0 {
		j.transcript.undelivered(messageID)
	}
}

func (j *job) closeStdin() {
	if !j.stdinOpen {
		return
	}
	j.stdinOpen = false
	if err := j.stream.CloseWrite(); err != nil {
		j.log.Warn("关掉编码代理的输入失败", "error", err)
	}
}

// 编码代理给出结果以后就在等下一条输入，关掉输入它才退出。
// 还有它没读到的话时先不关，这句话会引出下一轮。
// 过了 closeStdinGrace 它还是没有动静，sync 就不再等。
// 结果是提问时一直不关，等回答写进去。
func (j *job) afterOutput() {
	if j.transcript.outOfQuota && !j.pausedRunner {
		j.pausedRunner = true
		j.r.pause(j.transcript.resetsAt)
	}
	if question := j.transcript.question; question != "" {
		j.transcript.question = ""
		j.ask(question)
	}
	switch {
	case !j.transcript.turnEnded, j.transcript.asked:
		j.closeStdinAt = time.Time{}
	case j.transcript.allInputsRead():
		j.closeStdin()
	case j.closeStdinAt.IsZero():
		j.closeStdinAt = time.Now().Add(closeStdinGrace)
	}
}

func (j *job) ask(question string) {
	j.questions++
	if j.questions > maxQuestions {
		j.log.Debug("编码代理的提问次数用完了，让它按自己的推荐做")
		j.say(0, runnerHeader+noMoreQuestions, false)
		return
	}
	j.log.Debug("编码代理提了一个问题，等回答", "questions", j.questions)
	j.asking, j.askFailed = truncate.Runes(question, api.MaxQuestionRunes), false
}

func (j *job) answersQuestion(m api.Message) bool {
	_, known := j.transcript.claimed[m.ID]
	return m.Source != api.SourceRelay && !known
}

// 叫停以后不再同步，因为主程序连不上时一次同步要等很久，叫停的计时器排在它后面，后面几步会被一再推迟。
// 编码代理在这之后的回答由 deliver 交，进度不再上报。
func (j *job) sync(ctx context.Context) {
	if ctx.Err() != nil || j.stage != 0 {
		return
	}
	r, id := j.r, j.task.ID
	var renewal renewed
	if latest := j.latest.Swap(nil); latest != nil {
		renewal = *latest
	}
	if renewal.CancelRequested {
		j.stop(api.StatusCanceled, nil, cancelText)
	}
	// 来源不认识的消息可能是对提问的回答，只丢掉它的话，编码代理会一直等下去。
	if renewal.unsupported {
		j.stop(api.StatusFailed, []api.Failure{{Kind: api.FailureUnknownSource}}, unknownSourceText)
	}
	// 问题其实已经交到、只是响应丢了时，回答可能已经来了，再交一次会让人把同一个问题回答两遍。
	if j.askFailed && slices.ContainsFunc(renewal.Messages, j.answersQuestion) {
		j.asking = ""
	}
	// 输入关掉以后回答也写不进去了，问题就不再交。
	if j.asking != "" && j.stdinOpen {
		err := r.mainProgram.Ask(ctx, id, j.asking)
		j.askFailed = err != nil
		switch {
		case err == nil:
			j.asking = ""
		case refused(err):
			// 被拒绝的问题不会有人回答，不回一句的话任务会一直等下去。
			j.log.WarnContext(ctx, "主程序拒绝了编码代理的问题，让它按自己的推荐做", "error", err)
			j.asking = ""
			j.say(0, runnerHeader+notPassedOn, false)
		default:
			j.warn(ctx, "交编码代理的问题失败，稍后再试", err)
		}
	}
	for _, m := range renewal.Messages {
		if !j.transcript.claimMessage(m.ID) {
			continue
		}
		// 主程序不要编码代理对提问的回答再回一句，所以写的时候不带编号。
		replyTo := int64(0)
		if m.Source == api.SourceRelay {
			replyTo = m.ID
		}
		j.say(replyTo, messageHeaders[m.Source]+m.Text, m.Urgent)
	}
	j.transcript.answers = r.sendAnswers(ctx, id, j.transcript.answers, j.log)
	if events := j.transcript.pending(); len(events) > 0 {
		switch err := r.mainProgram.Report(ctx, id, events); {
		case err == nil:
			j.transcript.reported()
		case refused(err):
			// 留着被拒绝的这一批，后面的进度就都交不上去了。
			j.log.WarnContext(ctx, "主程序没有收下这一批进度", "error", err)
			j.transcript.reported()
		default:
			j.warn(ctx, "交进度失败，稍后再试", err)
		}
	}
	if !j.closeStdinAt.IsZero() && !time.Now().Before(j.closeStdinAt) {
		j.closeStdinAt = time.Time{}
		j.closeStdin()
	}
}

// warn 不记 ctx 结束以后失败的请求，那是 Runner 要停或者租约没了时中断的，不是异常。
func (j *job) warn(ctx context.Context, msg string, err error) {
	if ctx.Err() == nil {
		j.log.WarnContext(ctx, msg, "error", err)
	}
}

// 编码代理给出结果、输入也已经关掉以后才到的叫停不改任务的结局，但叫停的几步照样走完，用来结束沙箱。
func (j *job) stop(status string, failures []api.Failure, text string) {
	if j.stage != 0 {
		return
	}
	j.stage = 1
	if !j.transcript.turnEnded || j.stdinOpen {
		j.stopStatus, j.stopFailures = status, failures
	}
	j.say(0, text, true)
	j.closeStdin()
	j.escalate.Reset(stopGrace)
}

func (j *job) escalateStop() {
	switch j.stage {
	case 1:
		j.stage = 2
		j.stopSandbox(j.sandbox.Interrupt)
		j.escalate.Reset(saveCommitsGrace)
	case 2:
		j.stage = 3
		j.stopSandbox(j.sandbox.Kill)
		j.escalate.Reset(killGrace)
	case 3:
		// 强制结束失败或者输出一直不断时，关掉流让 read 退出，好让 execute 去删沙箱。
		_ = j.stream.Close()
	}
}

func (j *job) stopSandbox(how func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err := how(ctx); err != nil {
		j.log.Warn("结束沙箱失败", "error", err)
	}
}

// 输出结束以后沙箱应该很快就退出。
// 等不到就强制结束它，否则它会带着编码代理的凭证一直运行。
func (j *job) waitExit() (Exit, bool) {
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), exitGrace)
		exit, err := j.sandbox.Wait(ctx)
		cancel()
		if err == nil {
			return exit, true
		}
		j.log.Warn("等沙箱退出失败，强制结束它", "error", err)
		j.stopSandbox(j.sandbox.Kill)
	}
	return Exit{}, false
}
