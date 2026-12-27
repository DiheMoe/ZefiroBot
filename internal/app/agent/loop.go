package agent

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

// untrustedRead 只管这一轮，网页的内容其实留在整段里。
// 按段算的话，读过网页的一段里，超级用户要等压缩或新对话以后，才能再用只给超级用户用的插件工具和 MCP 工具。
type loop struct {
	*turn
	*segment
	settings      port.Settings
	model         llm.ResolvedModel
	toolKeys      map[string]port.ToolKey
	drawingModels []llm.DrawingModel
	fellBack      bool
	tools         []workspaceTool
	decls         []rules.ToolDecl
	fingerprint   string
	prefixTokens  int
	callCounts    map[string]int
	toolsClosed   bool
	untrustedRead rules.UntrustedSource
	scriptCalls   atomic.Int64
	imageData     map[string][]byte
	imagesDropped bool
}

// 换到别的协议的备用模型以后调用的工具，主模型看不到，由主模型接着做会把它们再做一遍，所以这时从备用模型开始。
func (l *loop) resumeModel(ctx context.Context) bool {
	if !rules.HiddenCalls(l.entries, l.model.Provider.Protocol) {
		return true
	}
	if l.settings.Fallback.Model == "" {
		return false
	}
	fallback, err := l.s.resolve(ctx, l.settings.Fallback, l.settings.Effort)
	if err != nil {
		l.s.warn(ctx, l.workspace, "读取备用模型失败", err)
		return false
	}
	if rules.HiddenCalls(l.entries, fallback.Provider.Protocol) {
		return false
	}
	l.model, l.fellBack = fallback, true
	return true
}

// 这一批输入可能是在全局预算用完之前进队的，所以回答之前再查一次。
// 读不到今天的花费时照常回答，最多多花这一轮的钱，否则这一批输入就得不到回答。
func (l *loop) refusedByGlobalBudget(ctx context.Context) bool {
	now := time.Now()
	storeCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	used, err := l.s.d.LLM.OverGlobalBudget(storeCtx, l.settings, l.newest.SpeakerID, now)
	cancel()
	if err != nil {
		l.s.warn(ctx, l.workspace, "读取今天的花费失败，这一轮照常回答", err)
	}
	if !used {
		return false
	}
	storeCtx, cancel = context.WithTimeout(ctx, storeTimeout)
	first, err := l.s.d.LLM.FirstGlobalNotice(storeCtx, l.newest.SpeakerID, now)
	cancel()
	if err != nil {
		l.s.warn(ctx, l.workspace, "记下预算的提醒失败，这次不提醒", err)
	}
	if first {
		if err := l.deliver(ctx, l.newest.ReplyTo, llm.GlobalBudgetText); err != nil && ctx.Err() == nil {
			l.s.warn(ctx, l.workspace, "发送 Agent 的回复失败", err)
		}
	}
	return true
}

// answer 在收尾之前返回错误时，这一轮之后由 Drain 接手。
func (l *loop) answer(ctx context.Context, deadline time.Time) error {
	if !time.Now().Before(deadline) || l.refusedByGlobalBudget(ctx) {
		return l.finish(ctx, l.turnSeq)
	}
	stopCtx, end, err := l.watch(ctx)
	if err != nil {
		return err
	}
	stopWorking := l.s.d.Replies.ShowTyping(ctx, l.workspace, l.newest.ReplyTo)
	resp, compacted, err := l.reply(ctx, stopCtx, deadline)
	stopWorking()
	stop, endErr := end()
	switch {
	case endErr != nil:
		return endErr
	case stop != rules.NotStopped:
		return l.stop(ctx, stop)
	}
	switch {
	// 存储出错时不收尾，也不发 failureText，留给之后接手的实例接着回答，接手的次数到了 MaxResumes 以后 resume 才放弃这一轮。
	case errors.Is(err, port.ErrConflict), errors.Is(err, errStore):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	// 期限比能回复这条消息的时间早 1 分钟，还来得及发这一句。
	case errors.Is(err, errToolsOverran), errors.Is(err, errReplyDeadline):
		l.s.warn(ctx, l.workspace, "过了回复期限，这一轮没有回答，日志里已有的内容留作下一轮的上下文", err)
		return l.notice(ctx, lateText)
	case errors.Is(err, port.ErrQuota):
		l.s.warn(ctx, l.workspace, "调用大模型失败", err)
		if err := l.notice(ctx, spendLimitText); err != nil {
			return err
		}
		l.s.d.LLM.AlertSpendLimit(ctx, l.workspace, l.model.Provider)
		return nil
	case err != nil:
		l.s.warn(ctx, l.workspace, "调用大模型失败", err)
		return l.notice(ctx, failureText)
	}
	text := rules.ReplyText(resp.Text, resp.StopReason)
	if !rules.Answered(resp.StopReason, resp.Text) {
		l.s.d.Logger.WarnContext(ctx, "模型没有给出回答", "workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID,
			"model", l.model.Model, "stop_reason", string(resp.StopReason))
	}
	if err := l.send(ctx, text); err != nil {
		return err
	}
	if err := l.finish(ctx, l.turnSeq); err != nil {
		return err
	}
	// 上限只算对话的部分。
	// 系统提示、工具和技能目录每次都一样，算进去的话，工具或者技能多的工作区没聊几轮就要压缩。
	if !compacted && resp.Usage.Prompt()-int64(l.prefixTokens) >= int64(l.settings.ContextLimit) {
		if err := l.compactAfterReply(ctx); err != nil {
			return err
		}
	}
	l.s.becomesIdle(idleConversation{workspace: l.workspace, nextSeq: l.nextSeq, requesterID: l.newest.SpeakerID, expires: time.Now().Add(l.model.CacheTTL())})
	return nil
}

// 日志里记下一条程序写的最终回复，下一轮的模型由此知道上一个问题不用再回答。
// 日志已经以这一轮的最终回答结尾时不再记，连着两条回复有的服务商会拒绝。
// 这些写入不随这次运行取消，进程正好在退出时，被停止的一轮也不会在重启以后被接着回答。
func (l *loop) stop(ctx context.Context, stop rules.StopKind) error {
	l.s.d.Logger.DebugContext(ctx, "停止了一轮", "workspace_kind", string(l.workspace.Kind), "workspace_id", l.workspace.ID,
		"reset", stop == rules.ResetStop)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if last := l.entries[len(l.entries)-1]; last.Reply == nil || !last.Reply.Final() {
		if err := l.fillPending(ctx, stoppedCallText, false); err != nil {
			return err
		}
		// resume 直接停止一轮，或者 reply 还没加载完工具时，l.fingerprint 还是空的，所以要先加载工具算出指纹。
		// 否则这条回复的指纹和现在的不同，它之前的回复都会去掉思考内容。
		if l.fingerprint == "" {
			if err := l.buildToolList(ctx); err != nil {
				return err
			}
		}
		stopped := rules.Reply{Protocol: l.model.Provider.Protocol, Text: stoppedText, StopReason: rules.StopEnd, Fingerprint: l.fingerprint}
		if err := l.append(ctx, rules.Entry{Reply: &stopped}); err != nil {
			return err
		}
	}
	if stop == rules.ResetStop {
		settings, err := l.s.d.Settings.Settings(ctx)
		if err != nil {
			return err
		}
		start, err := l.s.newStart(ctx, l.workspace, settings)
		if err != nil {
			return err
		}
		// 停止请求里没有记下谁要的新对话，所以群记忆的整理记在这一轮的发言人名下。
		if err := l.appendStart(ctx, start, settings, l.newest.SpeakerID); err != nil {
			return err
		}
	}
	return l.finish(ctx, l.turnSeq)
}

func (l *loop) request(ctx context.Context) (port.LLMRequest, error) {
	ep, err := l.model.Endpoint()
	if err != nil {
		return port.LLMRequest{}, err
	}
	start, msgs := rules.ModelMessages(l.entries, l.model.Provider.Protocol, l.fingerprint, l.model.ImageInput)
	// loadImages 读过 msgs 里的每一张图片，换成占位以后剩下的图片都已经读出来了。
	if lost := l.loadImages(ctx, msgs); lost != nil {
		dropped := rules.DropImages(l.entries, lost)
		if err := l.append(ctx, rules.Entry{Start: &dropped}); err != nil {
			return port.LLMRequest{}, err
		}
		start, msgs = rules.ModelMessages(l.entries, l.model.Provider.Protocol, l.fingerprint, l.model.ImageInput)
	}
	system := []string{l.s.prompt}
	if start.PersonaID != 0 {
		readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		persona, err := l.s.d.Settings.Persona(readCtx, start.PersonaID)
		cancel()
		if err != nil {
			return port.LLMRequest{}, fmt.Errorf("%w：%w", errStore, err)
		}
		system = append(system, personaHeading+persona)
	}
	l.prefixTokens = rules.PrefixTokens(system, l.decls) + rules.SkillCatalogTokens(start)
	return port.LLMRequest{
		Endpoint:        ep,
		Model:           l.model.Model,
		Effort:          rules.ClampEffort(l.model.Effort, l.model.Efforts),
		System:          system,
		Messages:        msgs,
		Images:          l.imageData,
		Tools:           l.decls,
		ForbidToolCalls: rules.ToolRounds(l.entries) >= maxToolRounds || l.toolsClosed,
		MaxTokens:       l.model.MaxTokens(),
		CacheKey:        rules.CacheKey(l.workspace),
	}, nil
}

// 模型调用和工具执行用 llmCtx，最晚在 deadline 取消，之后还能回复的 1 分钟留给发送。
// 追加条目用 ctx，所以这一轮被停止时已经拿到的结果照样追加。
func (l *loop) reply(ctx, stopCtx context.Context, deadline time.Time) (port.LLMResponse, bool, error) {
	llmCtx, cancel := context.WithDeadlineCause(stopCtx, deadline, errReplyDeadline)
	defer cancel()
	if err := l.buildToolList(ctx); err != nil {
		return port.LLMResponse{}, false, err
	}
	l.countEarlierCalls()
	skills, err := l.s.enabledSkills(ctx)
	if err != nil {
		return port.LLMResponse{}, false, fmt.Errorf("%w：%w", errStore, err)
	}
	start, ok := rules.UpdateSkills(l.entries, skills)
	if !ok {
		start, ok = rules.Prune(l.entries, l.turnSeq, time.Now(), l.model.CacheTTL())
	}
	if ok {
		if err := l.append(ctx, rules.Entry{Start: &start}); err != nil {
			return port.LLMResponse{}, false, err
		}
	}
	actor := l.s.actor(l.newest)
	compacted := false
	for {
		req, err := l.request(ctx)
		if err != nil {
			return port.LLMResponse{}, compacted, err
		}
		resp, err := l.s.completeAndRecord(llmCtx, l.model, req, port.PurposeReply, l.billing())
		if errors.Is(err, port.ErrContextTooLong) && !compacted {
			if err := l.compact(ctx, llmCtx, true); err != nil {
				return port.LLMResponse{}, true, err
			}
			compacted = true
			continue
		}
		// 没有回答多半是思考用完了输出上限，用同样的档位重发还会这样，所以按最低的档位重发一次，重发时禁止调用工具。
		lowest := rules.LowestEffort(l.model.Efforts)
		if err == nil && len(resp.Uses) == 0 && !rules.Answered(resp.StopReason, resp.Text) && resp.StopReason != rules.StopRefusal &&
			lowest != "" && lowest != req.Effort {
			req.Effort, req.ForbidToolCalls = lowest, true
			resp, err = l.s.completeAndRecord(llmCtx, l.model, req, port.PurposeReply, l.billing())
		}
		if l.fallBack(llmCtx, err) || l.dropRejectedImages(ctx, req, err) {
			continue
		}
		if err != nil {
			return port.LLMResponse{}, compacted, err
		}
		resp.Text, resp.Uses = rules.WithoutNUL(resp.Text, resp.Uses)
		reply := rules.Reply{
			Protocol:    l.model.Provider.Protocol,
			ProviderID:  l.model.Provider.ID,
			Model:       req.Model,
			Effort:      req.Effort,
			Raw:         resp.Raw,
			Text:        resp.Text,
			StopReason:  resp.StopReason,
			Uses:        resp.Uses,
			Fingerprint: l.fingerprint,
		}
		if err := l.append(ctx, rules.Entry{Reply: &reply}); err != nil {
			return port.LLMResponse{}, compacted, err
		}
		if len(resp.Uses) == 0 || resp.StopReason == rules.StopRefusal {
			return resp, compacted, nil
		}
		results := l.runTools(llmCtx, req, resp, actor)
		if !req.ForbidToolCalls && rules.Overflows(l.model.ContextWindow, rules.EstimateNextInput(resp.Usage, results), l.model.MaxTokens()) {
			l.toolsClosed = true
			last := &results[len(results)-1]
			last.Text += "\n\n" + contextFullText
			last.Loads, last.ClosesTools = nil, true
		}
		if err := l.append(ctx, rules.Entry{Results: results}); err != nil {
			return port.LLMResponse{}, compacted, err
		}
		switch {
		// 中转站可能不理会禁止调用工具的开关，这时不再请求，否则循环停不下来。
		case req.ForbidToolCalls:
			return port.LLMResponse{}, compacted, errCallsAfterToolsClosed
		case llmCtx.Err() != nil:
			return port.LLMResponse{}, compacted, errToolsOverran
		}
	}
}

func (l *loop) mayFallBack(ctx context.Context, err error) bool {
	switch {
	case err == nil, ctx.Err() != nil, l.fellBack, l.settings.Fallback.Model == "":
		return false
	}
	return unavailable(err)
}

func unavailable(err error) bool {
	return errors.Is(err, port.ErrUnavailable) || errors.Is(err, port.ErrRateLimited)
}

func (l *loop) fallBack(ctx context.Context, err error) bool {
	if !l.mayFallBack(ctx, err) {
		return false
	}
	fallback, ferr := l.s.resolve(ctx, l.settings.Fallback, l.settings.Effort)
	if ferr != nil {
		l.s.warn(ctx, l.workspace, "读取备用模型失败，这一轮不换模型", ferr)
		return false
	}
	if rules.HiddenCalls(l.entries, fallback.Provider.Protocol) {
		l.s.warn(ctx, l.workspace, "备用模型看不到这一轮已经调用过的工具，这一轮不换模型", err)
		return false
	}
	l.s.warn(ctx, l.workspace, "主模型暂时不可用，这一轮改用备用模型", err)
	l.model, l.fellBack = fallback, true
	l.declare()
	return true
}

func (s *Service) completeAndRecord(ctx context.Context, m llm.ResolvedModel, req port.LLMRequest, purpose string, billing llm.Billing) (port.LLMResponse, error) {
	started := time.Now()
	resp, err := m.Complete(ctx, req)
	if err != nil && errors.Is(context.Cause(ctx), errReplyDeadline) {
		err = fmt.Errorf("%w：%w", errReplyDeadline, err)
	}
	s.d.LLM.RecordCall(ctx, m, req, resp, purpose, started, billing)
	return resp, err
}

func (l *loop) billing() llm.Billing {
	return llm.Billing{Workspace: l.workspace, RequesterID: l.newest.SpeakerID, GlobalBudget: l.settings.GlobalBudget}
}
