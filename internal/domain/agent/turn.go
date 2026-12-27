package agent

import (
	"errors"
	"slices"
	"time"
)

const MaxResumes = 2

var (
	ErrTurnOutsideSegment = errors.New("这一轮的用户条目不在当前段里")
	ErrTurnWithoutInputs  = errors.New("这一轮的用户条目里没有对 Agent 说的话")
	ErrPastTurnDeadline   = errors.New("过了这一轮的回复期限")
	ErrTooManyResumes     = errors.New("这一轮接手的次数到了上限")
)

// 这些值原样存下来，改了以后已经存着的停止请求就对不上了。
type StopKind string

const (
	NotStopped StopKind = ""
	PlainStop  StopKind = "stop"
	ResetStop  StopKind = "reset"
)

// Stop 不是 NotStopped 时按停止收尾。
// 否则 Answer 不为 nil 时把它重新发出去，为 nil 时从日志接着调用模型。
// Apologize 只在 Resume 返回错误、放弃这一轮时有意义，表示还来得及回复一句没能回答。
type Resumption struct {
	Inputs    []Message
	Chat      []Message
	Deadline  time.Time
	Stop      StopKind
	Answer    *Reply
	Apologize bool
}

func Resume(entries []Entry, seq int64, resumes int, stop StopKind, window time.Duration, now time.Time) (Resumption, error) {
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.Seq == seq && e.User != nil })
	if i < 0 {
		return Resumption{}, ErrTurnOutsideSegment
	}
	var r Resumption
	for _, m := range entries[i].User {
		if m.Addressed {
			r.Inputs = append(r.Inputs, m)
		} else {
			r.Chat = append(r.Chat, m)
		}
	}
	if len(r.Inputs) == 0 {
		return r, ErrTurnWithoutInputs
	}
	r.Deadline = ReplyDeadline(r.Inputs[len(r.Inputs)-1].At, window)
	for _, e := range entries[i+1:] {
		if e.User != nil {
			break
		}
		if e.Reply != nil && e.Reply.Final() {
			r.Answer = e.Reply
		}
	}
	switch {
	// 按停止收尾不调用模型，也不发回复，所以不管过没过期、接手过几次都照做。
	case stop != NotStopped:
		r.Stop = stop
		return r, nil
	case resumes >= MaxResumes:
		r.Apologize = now.Before(r.Deadline)
		return r, ErrTooManyResumes
	case !now.Before(r.Deadline):
		return r, ErrPastTurnDeadline
	}
	return r, nil
}
