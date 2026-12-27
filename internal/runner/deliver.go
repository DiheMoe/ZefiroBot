package runner

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const (
	heartbeatEvery = 5 * time.Second
	retryEvery     = 5 * time.Second
	finishGrace    = 2 * time.Minute
	answerGrace    = 30 * time.Second
	answerPatience = 10 * time.Minute
)

type renewed struct {
	api.Renewal
	unsupported bool
}

// latest 只留最新的一个回复，因为主程序每次都给出全部没回答的带话，取消也不会撤回。
func (r *Runner) heartbeat(ctx context.Context, leaseID string, latest *atomic.Pointer[renewed], lost context.CancelCauseFunc, log *slog.Logger) {
	ticker := time.NewTicker(heartbeatEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		renewal, err := r.mainProgram.Renew(ctx, leaseID)
		unsupported := errors.Is(err, ErrUnsupported)
		switch {
		case err == nil, unsupported:
			latest.Store(&renewed{Renewal: renewal, unsupported: unsupported})
		case errors.Is(err, ErrGone):
			log.WarnContext(ctx, "租约已经失效，停掉沙箱")
			lost(ErrGone)
			return
		case ctx.Err() == nil:
			log.WarnContext(ctx, "续租约失败", "error", err)
		}
	}
}

// 回答要在结果之前交，因为主程序收下结果时会替还没回答的带话回答任务已经结束，之后交来的回答不再保存。
// 交结果的请求不随 ctx 取消。
// 交回答的请求随 ctx 取消，Runner 要停时没交完的回答留到停止阶段再交一次。
// Runner 要停以后，结果最多再试 finishGrace，因为 Runner 下一次启动不会补交这个结果，试得太久又会用完 Compose 的退出宽限期。
// 这时回答只在开头交一次，最多用 answerGrace，挂住的回答就不会占掉交结果的时间。
func (r *Runner) deliver(ctx context.Context, taskID int64, answers []answer, result api.ResultRequest, log *slog.Logger) {
	sending := context.WithoutCancel(ctx)
	giveUp := time.Now().Add(answerPatience)
	for ctx.Err() == nil {
		answers = r.sendAnswers(ctx, taskID, answers, log)
		if len(answers) > 0 && !time.Now().Before(giveUp) {
			log.ErrorContext(ctx, "带话的回答一直交不上去，不再等它们", "left", len(answers))
			answers = nil
		}
		if len(answers) == 0 && r.finish(sending, taskID, result, log) {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(retryEvery):
		}
	}
	last, cancel := context.WithTimeout(sending, finishGrace)
	defer cancel()
	answering, stopAnswering := context.WithTimeout(last, answerGrace)
	if left := r.sendAnswers(answering, taskID, answers, log); len(left) > 0 {
		log.ErrorContext(ctx, "Runner 要停了，交不上去的回答不再交", "left", len(left))
	}
	stopAnswering()
	for {
		if r.finish(last, taskID, result, log) {
			return
		}
		select {
		case <-last.Done():
			log.ErrorContext(ctx, "任务的结果没能交给主程序", "status", result.Status, "failures", result.Failures)
			return
		case <-time.After(retryEvery):
		}
	}
}

// 返回 true 表示不用再交，被主程序明确拒绝也算。
func (r *Runner) finish(ctx context.Context, taskID int64, result api.ResultRequest, log *slog.Logger) bool {
	err := r.mainProgram.Finish(ctx, taskID, result)
	switch {
	case err == nil:
		log.InfoContext(ctx, "任务结束", "status", result.Status, "failures", result.Failures)
		return true
	case refused(err):
		log.WarnContext(ctx, "主程序没有收下任务的结果", "status", result.Status, "error", err)
		return true
	}
	log.WarnContext(ctx, "交任务的结果失败，稍后再试", "error", err)
	return false
}

func refused(err error) bool {
	return errors.Is(err, ErrRefused) || errors.Is(err, ErrConflict) || errors.Is(err, ErrGone)
}

func (r *Runner) sendAnswers(ctx context.Context, taskID int64, answers []answer, log *slog.Logger) []answer {
	var left []answer
	for _, a := range answers {
		err := r.mainProgram.Answer(ctx, taskID, a.messageID, a.text)
		switch {
		case err == nil:
		case refused(err):
			log.WarnContext(ctx, "主程序没有收下带话的回答", "message", a.messageID, "error", err)
		case ctx.Err() != nil:
			left = append(left, a)
		default:
			log.WarnContext(ctx, "交带话的回答失败，稍后再试", "message", a.messageID, "error", err)
			left = append(left, a)
		}
	}
	return left
}
