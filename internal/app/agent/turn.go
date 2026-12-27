package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// newest 是最新那条对 Agent 说的消息。
// superUserMessages 是超级用户对 Agent 说的消息。
// 这几项在调用模型之前填好，一轮里不再变，所以工具在别的 goroutine 里读它们不用加锁。
type batch struct {
	newest            rules.Message
	mentioned         []string
	speakers          []plugin.Actor
	chatSpeakers      []plugin.Actor
	superUserMessages []rules.Message
	hasQuote          bool
}

// 群聊记录里没有记下群角色，所以也对 Agent 说了话的人只按他对 Agent 说的话算，否则管理员自己的群聊记录会降低 Authority，让他用不了插件工具里要工作区管理员权限的操作。
func (s *Service) batchOf(inputs, chat []rules.Message) batch {
	b := batch{newest: inputs[len(inputs)-1], mentioned: rules.Mentioned(inputs)}
	spoke := func(id string) bool {
		return slices.ContainsFunc(b.speakers, func(a plugin.Actor) bool { return a.ID == id })
	}
	for _, m := range inputs {
		if !spoke(m.SpeakerID) {
			b.speakers = append(b.speakers, s.actor(m))
		}
		if s.isSuperUser(m.SpeakerID) {
			b.superUserMessages = append(b.superUserMessages, m)
		}
	}
	for _, m := range chat {
		if !spoke(m.SpeakerID) {
			b.chatSpeakers = append(b.chatSpeakers, s.actor(m))
		}
	}
	b.hasQuote = slices.ContainsFunc(slices.Concat(inputs, chat), func(m rules.Message) bool { return m.Quote != nil })
	return b
}

// 超级用户问完以后，别人对 Agent 说的话可能排进同一批，变成 newest，所以任务的工具按超级用户说的最后一条来做。
func (b batch) taskRequest() rules.Message {
	if n := len(b.superUserMessages); n > 0 {
		return b.superUserMessages[n-1]
	}
	return b.newest
}

// card、cardReserved、answerImageKey、generatedImage、drawing、renders、uploads、newWebsites、toolImages、sent 和 revised 由工具在别的 goroutine 里写，超时以后被丢下的工具还可能在运行，所以读写它们要拿 mu。
// buttons 在并发执行工具的 goroutine 里追加，追加时要拿 mu，交付时这些 goroutine 都已经结束，读它不用拿。
type turn struct {
	*leaseHolder
	turnSeq int64
	batch
	mu             sync.Mutex
	card           *taskrules.Task
	cardReserved   bool
	answerImageKey string
	generatedImage bool
	drawing        bool
	renders        int
	uploads        int
	newWebsites    int
	toolImages     map[string]toolImage
	sent           sentMessages
	revised        map[string]bool
	buttons        []port.PluginButton
	publishing     chan struct{}
}

func (h *leaseHolder) newTurn(turnSeq int64, b batch) *turn {
	return &turn{leaseHolder: h, turnSeq: turnSeq, batch: b, revised: map[string]bool{}, publishing: make(chan struct{}, 1)}
}

// notice 发的说明不在日志里，所以先收尾，收尾时确认了租约才发，别的运行已经接手时什么也不发。
// 收尾以后这一轮不会再被接手，所以说明最多发一次，发不出去只记日志。
func (t *turn) notice(ctx context.Context, text string) error {
	if err := t.finish(ctx, t.turnSeq); err != nil {
		return err
	}
	if err := t.deliver(ctx, t.newest.ReplyTo, text); err != nil && ctx.Err() == nil {
		t.s.warn(ctx, t.workspace, "发送 Agent 的回复失败", err)
	}
	return nil
}

// 接手的一轮发起过任务时，模型不能再发起第二个，任务的卡片还没发出去就由这一轮补发。
func (t *turn) restoreTask(ctx context.Context, taskID int64) {
	if taskID == 0 || t.s.d.Tasks == nil {
		return
	}
	t.cardReserved = true
	su, err := t.s.d.Tasks.SuperUser(t.s.actor(t.taskRequest()))
	if err != nil {
		t.s.warn(ctx, t.workspace, "读取这一轮发起的任务失败，不再补发它的确认卡片", err)
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	task, err := su.Task(readCtx, taskID)
	if err != nil {
		t.s.warn(ctx, t.workspace, "读取这一轮发起的任务失败，不再补发它的确认卡片", err)
		return
	}
	if task.Status == taskrules.Pending && task.CardShownAt.IsZero() {
		t.card = &task
	}
}

// send 只在发送因为这次运行被取消、或者一条都没发出去而失败时返回错误，这一轮留给之后补发。
func (t *turn) send(ctx context.Context, text string) error {
	err := t.deliver(ctx, t.newest.ReplyTo, text)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, port.ErrNotSent):
		return err
	}
	t.s.warn(ctx, t.workspace, "发送 Agent 的回复失败", err)
	return nil
}

// end 之后再来的停止请求找不到这一轮，所以发不发回复只看 end 的结果。
// end 出错时不知道有没有停止请求，这一轮不回答，留给之后接手，接手的实例读得到记下的请求。
func (t *turn) watch(ctx context.Context) (stopCtx context.Context, end func() (rules.StopKind, error), err error) {
	turn := port.RunningTurn{Token: t.token, Seq: t.turnSeq, Speakers: make([]string, len(t.speakers))}
	for i, a := range t.speakers {
		turn.Speakers[i] = a.ID
	}
	writeCtx, cancelWrite := context.WithTimeout(ctx, storeTimeout)
	ok, err := t.s.d.Leases.StartAnswering(writeCtx, t.workspace, turn)
	cancelWrite()
	switch {
	case err != nil:
		return nil, nil, err
	case !ok:
		return nil, nil, fmt.Errorf("记下进行中的一轮：%w", port.ErrConflict)
	}
	stopCtx, cancel := context.WithCancelCause(ctx)
	var watching sync.WaitGroup
	watching.Go(func() {
		ticker := time.NewTicker(stopCheckEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stopCtx.Done():
				return
			case <-ticker.C:
				// 读失败时不记日志，下一秒再读。
				// 数据库一直连不上时，续期会失败并结束这次运行。
				readCtx, cancelRead := context.WithTimeout(stopCtx, storeTimeout)
				stop, err := t.s.d.Leases.StopRequested(readCtx, t.workspace, turn)
				cancelRead()
				if err == nil && stop {
					cancel(errStopped)
					return
				}
			}
		}
	})
	end = func() (rules.StopKind, error) {
		cancel(nil)
		watching.Wait()
		writeCtx, cancelWrite := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
		defer cancelWrite()
		stop, err := t.s.d.Leases.StopAnswering(writeCtx, t.workspace, turn)
		if err != nil {
			return rules.NotStopped, err
		}
		if stop == rules.NotStopped && errors.Is(context.Cause(stopCtx), errStopped) {
			stop = rules.PlainStop
		}
		return stop, nil
	}
	return stopCtx, end, nil
}

func (t *turn) deliver(ctx context.Context, replyTo, text string) error {
	card := t.pendingCard()
	// 卡片已经到了用户手里，这次运行接着被取消也要记下，否则他照着卡片确认会被拒绝。
	shown := func() {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
		defer cancel()
		if err := t.s.d.Tasks.MarkCardShown(writeCtx, card.ID); err != nil {
			t.s.warn(ctx, t.workspace, "记下确认卡片已经发出失败", err)
		}
	}
	return t.s.d.Replies.Deliver(ctx, t.workspace, replyTo, port.AgentReply{Card: card, Image: t.pendingImage(), Buttons: t.buttons, Text: text}, shown)
}

// 同一个插件交来数据相同的按钮时只留第一个，例如模型用同样的参数设了两次同一个提醒。
func (t *turn) addButtons(pluginID string, buttons []plugin.Button) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range buttons {
		if !slices.ContainsFunc(t.buttons, func(had port.PluginButton) bool { return had.Plugin == pluginID && had.Data == b.Data }) {
			t.buttons = append(t.buttons, port.PluginButton{Plugin: pluginID, Button: b})
		}
	}
}
