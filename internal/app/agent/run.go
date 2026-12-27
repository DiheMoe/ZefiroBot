package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	memoryapp "github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/logctx"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	queueLimit     = 20
	hourlyLimit    = 20
	leaseTTL       = 30 * time.Second
	renewEvery     = leaseTTL / 3
	stopCheckEvery = time.Second
	// 续期一直失败的运行在租约到期前 renewMargin 停下，因为 QQ 的发送不检查租约，别的副本接手以后两边可能都发回答。
	renewMargin = 5 * time.Second
	// Drain 这条路上的存储调用都要有期限，没有别的期限时套 storeTimeout。
	// 租约由另一个 goroutine 续期，一次调用卡住时续期照常成功，这个工作区会一直被这次运行占着，别的副本接不了手。
	storeTimeout = 5 * time.Second
	// 回复之后压缩时，队列里后来的输入都在等，压缩最多占用它们回复期限里的 10 分钟。
	compactTimeout = 10 * time.Minute
)

const (
	failureText    = "智能对话暂时不可用，请稍后再试"
	spendLimitText = "机器人暂时不可用，已通知管理员。"
	stoppedText    = "（本次回答已停止）"
	lateText       = "（回答超时，请将问题拆分后重试）"
)

var errStopped = errors.New("用户停止了这一轮")

var errReplyDeadline = errors.New("过了这一批输入的回复期限")

var errToolsOverran = errors.New("工具执行完的时候已经过了回复期限")

var errCallsAfterToolsClosed = errors.New("已经禁止调用工具，模型仍然返回了工具调用")

var errCallsHidden = errors.New("主模型和备用模型都看不到这一轮已经调用过的工具")

// reply 用到的存储调用出错时包上 errStore，answer 靠它把存储的错误和模型的错误分开。
var errStore = errors.New("读写存储失败")

func (s *Service) requireEnabled(ctx context.Context, workspace plugin.Workspace) error {
	enabled, err := s.d.Access.Enabled(ctx, workspace, Descriptor.ID)
	if err == nil && !enabled {
		return ErrDisabled
	}
	return err
}

func (s *Service) Submit(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, m rules.Message) error {
	err := s.requireEnabled(ctx, workspace)
	if errors.Is(err, ErrDisabled) {
		return s.submitWhileOff(ctx, workspace, actor, m)
	}
	if err != nil {
		return err
	}
	settings, err := s.d.Settings.Settings(ctx)
	if err != nil {
		return err
	}
	if settings.Main.Model == "" {
		return ErrNoModel
	}
	// 预算先于限流检查，被预算拒绝的消息不占每小时的次数，之后也不会收到“提问太频繁”。
	if err := s.d.LLM.CheckBudgets(ctx, settings, actor.ID); err != nil {
		return err
	}
	if !actor.SuperUser {
		n, err := s.d.Asks.RecordAsk(ctx, actor.ID, time.Now())
		if err != nil {
			return err
		}
		switch {
		case n == hourlyLimit+1:
			return ErrTooFrequent
		case n > hourlyLimit+1:
			return ErrSilenced
		}
	}
	n, err := s.d.Conversation.QueueLen(ctx, workspace)
	if err != nil {
		return err
	}
	if n >= queueLimit {
		// 队列满了不等扫描，早一点处理队列里的输入。
		s.wakeUp(ctx, workspace)
		s.d.Logger.WarnContext(ctx, "排队的消息满了，没有收下这一条", "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID)
		return ErrQueueFull
	}
	return s.enqueue(ctx, workspace, actor, m)
}

// 没有人启用过智能对话的工作区不存消息，否则第一次启用时会回答一批启用以前的消息。
// 关着时机器人不出声，所以不能排队的输入一律返回 ErrDisabled。
// 这里不看队列有没有满，多出来的由 trim 去掉最早的，否则关久了队列里全是过了回复期限的输入。
func (s *Service) submitWhileOff(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, m rules.Message) error {
	switched, err := s.d.Access.EverSwitched(ctx, workspace, Descriptor.ID)
	if err != nil {
		return err
	}
	if !switched {
		return ErrDisabled
	}
	settings, err := s.d.Settings.Settings(ctx)
	if err != nil {
		return err
	}
	over, err := s.d.LLM.OverBudget(ctx, settings, actor.ID)
	if err != nil {
		return err
	}
	if settings.Main.Model == "" || over {
		return ErrDisabled
	}
	if !actor.SuperUser {
		n, err := s.d.Asks.RecordAsk(ctx, actor.ID, time.Now())
		if err != nil {
			return err
		}
		if n > hourlyLimit {
			return ErrDisabled
		}
	}
	return s.enqueue(ctx, workspace, actor, m)
}

func (s *Service) enqueue(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, m rules.Message) error {
	m.SpeakerID, m.At, m.Addressed = actor.ID, time.Now(), true
	m.SuperUser, m.Role = actor.SuperUser, actor.Role
	if err := s.d.Conversation.Enqueue(ctx, workspace, m); err != nil {
		return err
	}
	s.wakeUp(ctx, workspace)
	return nil
}

func (s *Service) CollectChat(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, m rules.Message) error {
	if err := s.requireEnabled(ctx, workspace); err != nil {
		return err
	}
	m.SpeakerID, m.At, m.Addressed, m.ReplyTo = actor.ID, time.Now(), false, ""
	m.SuperUser = actor.SuperUser
	return s.d.ChatRecords.AppendChat(ctx, workspace, m)
}

func (s *Service) WaitingWorkspaces(ctx context.Context) ([]plugin.Workspace, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return s.d.Conversation.WaitingWorkspaces(ctx)
}

func (s *Service) Drain(ctx context.Context, workspace plugin.Workspace) {
	for ctx.Err() == nil && !s.stopping() {
		acquiring := time.Now()
		storeCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		token, ok, err := s.d.Leases.Acquire(storeCtx, workspace, leaseTTL)
		cancel()
		if err != nil {
			s.warn(ctx, workspace, "获取 Agent 的租约失败", err)
			return
		}
		if !ok {
			return
		}
		if !s.hold(ctx, workspace, token, acquiring) {
			return
		}
		// 释放租约之后再查一次。
		// 释放前一刻进队的输入，它唤醒的 Drain 拿不到租约，只能由这里接着处理。
		storeCtx, cancel = context.WithTimeout(ctx, storeTimeout)
		n, err := s.d.Conversation.QueueLen(storeCtx, workspace)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				s.warn(ctx, workspace, "读取 Agent 的队列失败", err)
			}
			return
		}
		if n == 0 {
			return
		}
	}
}

func (s *Service) hold(ctx context.Context, workspace plugin.Workspace, token string, acquiring time.Time) (drained bool) {
	h := &leaseHolder{s: s, workspace: workspace, token: token}
	runCtx, cancel := context.WithCancelCause(ctx)
	var renewing sync.WaitGroup
	renewing.Go(func() { s.renew(runCtx, cancel, workspace, token, acquiring) })
	defer func() {
		cancel(nil)
		renewing.Wait()
		s.release(ctx, workspace, token)
	}()
	for {
		more, err := s.nextTurn(runCtx, h)
		// 租约没续上时 runCtx 被取消，真正的原因在 Cause 里。
		if cause := context.Cause(runCtx); err != nil && cause != nil && ctx.Err() == nil {
			err = cause
		}
		switch {
		case err == nil && more && !s.stopping():
			continue
		case err == nil, ctx.Err() != nil, errors.Is(err, ErrDisabled):
		case errors.Is(err, port.ErrConflict):
			s.warn(ctx, workspace, "别的运行已经接手这个工作区，这次运行停止", err)
		default:
			s.warn(ctx, workspace, "Agent 运行失败", err)
		}
		return err == nil
	}
}

// renew 续期出错时下一次再试，到 expires 还没有续上才取消这次运行，否则数据库抖一下就打断正在回答的一轮，模型要重新调用一次。
// expires 从获取或最近一次成功的续期发出请求的时刻算起，数据库记下的到期时间不会早于这个时刻加 leaseTTL。
func (s *Service) renew(ctx context.Context, cancel context.CancelCauseFunc, workspace plugin.Workspace, token string, acquiring time.Time) {
	ticker := time.NewTicker(renewEvery)
	defer ticker.Stop()
	expires := acquiring.Add(leaseTTL - renewMargin)
	expiring := time.NewTimer(time.Until(expires))
	defer expiring.Stop()
	var failure error
	for {
		select {
		case <-ctx.Done():
			return
		case <-expiring.C:
			cancel(fmt.Errorf("续期 Agent 的租约：%w", failure))
			return
		case <-ticker.C:
		}
		sending := time.Now()
		writeCtx, stop := context.WithTimeout(ctx, min(storeTimeout, time.Until(expires)))
		ok, err := s.d.Leases.Renew(writeCtx, workspace, token, leaseTTL)
		stop()
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			failure = err
			s.warn(ctx, workspace, "续期 Agent 的租约失败，下一次再试", err)
		case !ok:
			cancel(errors.New("续期 Agent 的租约：租约已经不属于这次运行"))
			return
		default:
			expires = sending.Add(leaseTTL - renewMargin)
			expiring.Reset(time.Until(expires))
		}
	}
}

type leaseHolder struct {
	s         *Service
	workspace plugin.Workspace
	token     string
}

// 智能对话在这里关着时返回 ErrDisabled，输入留在队列里，重新启用以后由定时扫描接着处理。
func (s *Service) nextTurn(ctx context.Context, h *leaseHolder) (bool, error) {
	readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	unfinished, err := s.d.Conversation.UnfinishedTurn(readCtx, h.workspace)
	cancel()
	switch {
	case err == nil:
		return true, s.resume(ctx, h, unfinished)
	case !errors.Is(err, port.ErrNotFound):
		return false, err
	}
	readCtx, cancel = context.WithTimeout(ctx, storeTimeout)
	queued, err := s.d.Conversation.Queue(readCtx, h.workspace)
	cancel()
	if err != nil || len(queued) == 0 {
		return false, err
	}
	readCtx, cancel = context.WithTimeout(ctx, storeTimeout)
	err = s.requireEnabled(readCtx, h.workspace)
	cancel()
	if errors.Is(err, ErrDisabled) {
		return false, cmp.Or(h.trim(ctx, queued), err)
	}
	if err != nil {
		return false, err
	}
	settings, main, seg, err := h.begin(ctx)
	if err != nil {
		return false, err
	}
	// 新的用户条目要排在补上的工具结果后面，接口要求每个工具调用后面紧跟着它的结果。
	if err := seg.fillPending(ctx, lostResultText, true); err != nil {
		return false, err
	}
	inputs := make([]rules.Message, len(queued))
	taken := make([]int64, len(queued))
	for i, q := range queued {
		inputs[i], taken[i] = q.Message, q.ID
	}
	inputs, chat, chatIDs := h.receive(ctx, main, inputs)
	chat = rules.SelectChat(chat, inputs[len(inputs)-1].At)
	b := s.batchOf(inputs, chat)
	msgs := append(chat, inputs...)
	recalls, forgotten, err := s.d.Memory.Recall(ctx, h.workspace, seg.entries, b.speakers)
	if err != nil {
		return false, err
	}
	updates, err := s.taskUpdates(ctx, h.workspace, b.speakers, rules.LastTurnAt(seg.entries))
	if err != nil {
		return false, err
	}
	seq, err := seg.commit(ctx, rules.Entry{User: msgs, Recalls: recalls, Forgotten: forgotten, TaskUpdates: updates}, taken, chatIDs)
	if err != nil {
		return false, err
	}
	l := &loop{turn: h.newTurn(seq, b), segment: seg, settings: settings, model: main}
	return true, l.answer(withTurn(ctx, seq), rules.ReplyDeadline(l.newest.At, s.d.ReplyWindow))
}

func withTurn(ctx context.Context, seq int64) context.Context {
	return logctx.With(ctx, slog.Int64("turn_seq", seq))
}

func (h *leaseHolder) trim(ctx context.Context, queued []port.Queued) error {
	if len(queued) <= queueLimit {
		return nil
	}
	ids := make([]int64, len(queued)-queueLimit)
	for i := range ids {
		ids[i] = queued[i].ID
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return h.s.d.Conversation.DropQueued(ctx, h.workspace, h.token, ids)
}

func (s *Service) resume(ctx context.Context, h *leaseHolder, u port.UnfinishedTurn) error {
	ctx = withTurn(ctx, u.Seq)
	storeCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	entries, err := s.d.Conversation.Segment(storeCtx, h.workspace)
	cancel()
	if err != nil {
		return err
	}
	plan, err := rules.Resume(entries, u.Seq, u.Resumes, u.Stop, s.d.ReplyWindow, time.Now())
	if err != nil {
		s.warn(ctx, h.workspace, "放弃没有收尾的一轮", err)
		if !plan.Apologize {
			return h.finish(ctx, u.Seq)
		}
		return h.newTurn(u.Seq, s.batchOf(plan.Inputs, plan.Chat)).notice(ctx, failureText)
	}
	// 先记下接手的次数再做别的，这样每次都在同一步失败的一轮最多重来 MaxResumes 次。
	storeCtx, cancel = context.WithTimeout(ctx, storeTimeout)
	err = s.d.Conversation.ResumeTurn(storeCtx, h.workspace, h.token, u.Seq)
	cancel()
	if err != nil {
		return err
	}
	log := s.d.Logger.With("workspace_kind", string(h.workspace.Kind), "workspace_id", h.workspace.ID)
	t := h.newTurn(u.Seq, s.batchOf(plan.Inputs, plan.Chat))
	if plan.Answer != nil && plan.Stop == rules.NotStopped {
		log.InfoContext(ctx, "补发没有收尾的一轮的回答")
		t.restoreTask(ctx, u.TaskID)
		t.restoreImage(entries)
		if err := t.send(ctx, rules.ReplyText(plan.Answer.Text, plan.Answer.StopReason)); err != nil {
			return err
		}
		return t.finish(ctx, t.turnSeq)
	}
	settings, main, seg, err := h.begin(ctx)
	if err != nil {
		return err
	}
	l := &loop{turn: t, segment: seg, settings: settings, model: main}
	if plan.Stop != rules.NotStopped {
		return l.stop(ctx, plan.Stop)
	}
	log.InfoContext(ctx, "接着回答没有收尾的一轮", "resumes", u.Resumes+1)
	l.restoreTask(ctx, u.TaskID)
	l.restoreImage(entries)
	if err := l.fillPending(ctx, lostResultText, true); err != nil {
		return err
	}
	if !l.resumeModel(ctx) {
		s.warn(ctx, h.workspace, "放弃没有收尾的一轮", errCallsHidden)
		return l.notice(ctx, failureText)
	}
	return l.answer(ctx, plan.Deadline)
}

func (h *leaseHolder) begin(ctx context.Context) (port.Settings, llm.ResolvedModel, *segment, error) {
	readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	settings, err := h.s.d.Settings.Settings(readCtx)
	cancel()
	if err != nil {
		return port.Settings{}, llm.ResolvedModel{}, nil, err
	}
	if settings.Main.Model == "" {
		return port.Settings{}, llm.ResolvedModel{}, nil, ErrNoModel
	}
	main, err := h.s.resolve(ctx, settings.Main, settings.Effort)
	if err != nil {
		return port.Settings{}, llm.ResolvedModel{}, nil, err
	}
	readCtx, cancel = context.WithTimeout(ctx, storeTimeout)
	entries, err := h.s.d.Conversation.Segment(readCtx, h.workspace)
	cancel()
	if err != nil {
		return port.Settings{}, llm.ResolvedModel{}, nil, err
	}
	seg := &segment{holder: h, entries: entries, nextSeq: rules.NextSeq(entries)}
	if len(entries) == 0 {
		start, err := h.s.newStart(ctx, h.workspace, settings)
		if err != nil {
			return port.Settings{}, llm.ResolvedModel{}, nil, err
		}
		if err := seg.append(ctx, rules.Entry{Start: &start}); err != nil {
			return port.Settings{}, llm.ResolvedModel{}, nil, err
		}
	}
	return settings, main, seg, nil
}

// finish 不随这次运行取消，回复发出去以后进程正好退出时，这一轮也不会被再补发一次。
func (h *leaseHolder) finish(ctx context.Context, turnSeq int64) error {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	return h.s.d.Conversation.FinishTurn(writeCtx, h.workspace, h.token, turnSeq)
}

// 返回 nil 时停止请求已经记在这一轮上，持有租约的实例发回答之前先查它，查到了就不发。
func (s *Service) Stop(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor) error {
	if err := s.requireEnabled(ctx, workspace); err != nil {
		return err
	}
	turn, ok, err := s.d.Leases.RunningTurn(ctx, workspace)
	switch {
	case err != nil:
		return err
	case !ok:
		return ErrNothingToStop
	case !slices.Contains(turn.Speakers, actor.ID) && !plugin.WorkspaceAdmin.Allows(workspace.Kind, actor):
		return &plugin.Denied{Need: plugin.WorkspaceAdmin, Who: "提问者、群主、管理员和超级用户"}
	}
	return s.requestStop(ctx, workspace, turn, rules.PlainStop)
}

func (s *Service) requestStop(ctx context.Context, workspace plugin.Workspace, turn port.RunningTurn, stop rules.StopKind) error {
	ok, err := s.d.Leases.RequestStop(ctx, workspace, turn, stop)
	switch {
	case err != nil:
		return err
	case !ok:
		return ErrNothingToStop
	}
	return nil
}

// 一轮进行中时 Reset 请求停下它，stopped 为 true，持有租约的实例停下以后自己开始新的对话，再接着处理队列里的输入。
// 不等租约释放，否则持有租约的实例接着处理队列时，新对话会一直等下去。
func (s *Service) Reset(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor) (stopped bool, err error) {
	if err := s.requireEnabled(ctx, workspace); err != nil {
		return false, err
	}
	if err := plugin.Require(plugin.WorkspaceAdmin, workspace, actor); err != nil {
		return false, err
	}
	token, ok, err := s.d.Leases.Acquire(ctx, workspace, leaseTTL)
	if err != nil {
		return false, err
	}
	if !ok {
		turn, running, err := s.d.Leases.RunningTurn(ctx, workspace)
		switch {
		case err != nil:
			return false, err
		case !running:
			return false, ErrBusy
		}
		switch err := s.requestStop(ctx, workspace, turn, rules.ResetStop); {
		case errors.Is(err, ErrNothingToStop):
			return false, ErrBusy
		case err != nil:
			return false, err
		}
		return true, nil
	}
	defer func() {
		s.release(ctx, workspace, token)
		// Reset 占着租约时进队的输入，它们的 Drain 拿不到租约就结束了，放掉租约以后再处理一次。
		if err == nil {
			s.wakeUp(ctx, workspace)
		}
	}()
	settings, err := s.d.Settings.Settings(ctx)
	if err != nil {
		return false, err
	}
	start, err := s.newStart(ctx, workspace, settings)
	if err != nil {
		return false, err
	}
	entries, err := s.d.Conversation.Segment(ctx, workspace)
	if err != nil {
		return false, err
	}
	e := rules.Entry{Seq: rules.NextSeq(entries), At: time.Now(), Start: &start}
	return false, s.d.Conversation.AppendStart(ctx, workspace, token, e, memoryapp.DigestOf(settings, entries, 0, actor.ID))
}

func (s *Service) newStart(ctx context.Context, workspace plugin.Workspace, settings port.Settings) (rules.Start, error) {
	memory, err := s.d.Memory.Snapshot(ctx, workspace)
	if err != nil {
		return rules.Start{}, err
	}
	skills, err := s.enabledSkills(ctx)
	if err != nil {
		return rules.Start{}, err
	}
	return rules.Start{PersonaID: settings.PersonaID, Recalls: memory, Skills: skills}, nil
}

// 释放另开期限，ctx 已经结束时也要放掉，否则别的副本要等租约过期才能接手。
func (s *Service) release(ctx context.Context, workspace plugin.Workspace, token string) {
	release, stop := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer stop()
	if err := s.d.Leases.Release(release, workspace, token); err != nil {
		s.warn(ctx, workspace, "释放 Agent 的租约失败", err)
	}
}

func (s *Service) resolve(ctx context.Context, c port.ModelSetting, effort rules.Effort) (llm.ResolvedModel, error) {
	m, err := s.d.LLM.Resolve(ctx, c, effort)
	if err != nil {
		return llm.ResolvedModel{}, err
	}
	if s.d.ImageStore == nil {
		m.ImageInput = rules.ImagesDisabled
	}
	return m, nil
}
