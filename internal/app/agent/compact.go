package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

// 回复已经发出去了，除了被别的运行接手和运行被取消，压缩失败只记下来，下一轮再压缩，否则队列里后来的输入要等到下一次触发才处理。
func (l *loop) compactAfterReply(ctx context.Context) error {
	llmCtx, cancel := context.WithTimeout(ctx, compactTimeout)
	defer cancel()
	err := l.compact(ctx, llmCtx, false)
	if err == nil || errors.Is(err, port.ErrConflict) || ctx.Err() != nil {
		return err
	}
	l.s.warn(ctx, l.workspace, "回复之后的压缩失败，下次再压缩", err)
	return nil
}

// 模型用 llmCtx 调用，开始条目用 ctx 追加。
// llmCtx 被取消，或者回复之后的压缩没有得到摘要时日志保持不变，下次压缩时再试，因为沿用上一份摘要会丢掉要折叠的几轮。
// forced 表示上下文已经太长，这时服务商暂时不可用或者限流也让日志保持不变，返回错误让这一轮失败，下一轮再压缩。
// forced 时因为别的原因没有得到摘要，只能沿用上一份，否则之后的每一轮都会失败。
func (l *loop) compact(ctx, llmCtx context.Context, forced bool) error {
	start, _ := rules.ModelMessages(l.entries, l.model.Provider.Protocol, l.fingerprint, l.model.ImageInput)
	fold, firstKept, over := rules.Cut(l.entries, l.settings.KeepTokens)
	prunedBefore := start.PrunedBefore
	// 压缩本来就要重写缓存，所以趁这时清掉太长的最后一轮的工具结果和图片，留下它的回答。
	// forced 时最后一轮还没有回答完，还要用它们。
	if over && !forced {
		prunedBefore = l.nextSeq
	}
	summary := start.Summary
	if len(fold) > 0 {
		text, err := l.summarize(llmCtx, start.Summary, fold)
		switch {
		case err == nil:
			summary = text
		case llmCtx.Err() != nil, !forced:
			return err
		case unavailable(err):
			return fmt.Errorf("写摘要：%w", err)
		default:
			l.s.warn(ctx, l.workspace, "压缩失败，沿用上一份摘要", err)
		}
	}
	return l.startSegment(ctx, rules.Start{Summary: summary, FirstKept: firstKept, PrunedBefore: prunedBefore}, l.settings, l.newest.SpeakerID)
}

func summaryInput(previous, transcript string) string {
	input := "要整理的对话：\n\n" + transcript
	if previous != "" {
		input = "上一份摘要：\n\n" + previous + "\n\n" + input
	}
	return input
}

// 上下文太长而摘要又写不出来时，compact 只能沿用旧摘要，丢掉要折叠的几轮，这比多调用几次模型更糟，所以依次换模型再写。
// 最后一次是永久的错误、途中又碰到过暂时的故障时，按暂时的故障返回，compact 让这一轮失败，因为下一轮那个模型可能就写得出来了。
// 永久的错误来自回答的模型时也留在错误链里，answer 照样按它回复和告警，例如花费到了上限。
// 来自备用模型时只写进文字，不进错误链，否则 answer 会把备用模型到了花费上限说成回答的模型的。
// ctx 结束时原样返回，answer 要从错误链里认出过了回复期限。
func (l *loop) summarize(ctx context.Context, previous string, fold []rules.Entry) (string, error) {
	input := summaryInput(previous, rules.Transcript(fold))
	var transient error
	if m, ok := l.s.d.LLM.CompactionFits(ctx, l.settings, l.workspace, summaryPrompt, input); ok {
		text, err := l.s.summarizeWith(ctx, m, input, l.billing())
		if err == nil || ctx.Err() != nil {
			return text, err
		}
		l.s.warn(ctx, l.workspace, "压缩模型没有写出摘要，改用回答的模型再写一次", err)
		if unavailable(err) {
			transient = err
		}
	}
	text, err := l.s.summarizeWith(ctx, l.model, input, l.billing())
	m, fellBack := l.summaryFallback(ctx, err)
	if fellBack {
		transient = err
		text, err = l.s.summarizeWith(ctx, m, input, l.billing())
	}
	switch {
	case err == nil, transient == nil, ctx.Err() != nil, unavailable(err):
		return text, err
	case fellBack:
		return "", fmt.Errorf("%w（最后一次：%v）", transient, err)
	}
	return "", fmt.Errorf("%w（最后一次：%w）", transient, err)
}

// 摘要是一次单独的纯文字请求，用不着看到这一轮的工具调用，所以不经过 fallBack 的跨协议检查，也不切换这一轮回答的模型。
func (l *loop) summaryFallback(ctx context.Context, err error) (llm.ResolvedModel, bool) {
	if !l.mayFallBack(ctx, err) {
		return llm.ResolvedModel{}, false
	}
	m, ferr := l.s.resolve(ctx, l.settings.Fallback, l.settings.Effort)
	if ferr != nil {
		l.s.warn(ctx, l.workspace, "读取备用模型失败，摘要不换模型", ferr)
		return llm.ResolvedModel{}, false
	}
	l.s.warn(ctx, l.workspace, "回答的模型写不了摘要，改用备用模型写", err)
	return m, true
}

func (s *Service) summarizeWith(ctx context.Context, m llm.ResolvedModel, input string, billing llm.Billing) (string, error) {
	req, err := m.OneShotRequest(summaryPrompt, input)
	if err != nil {
		return "", err
	}
	resp, err := s.completeAndRecord(ctx, m, req, port.PurposeCompaction, billing)
	if errors.Is(err, port.ErrContextTooLong) {
		return "", fmt.Errorf("这份摘要用不了，已经丢弃：模型 %s，档位 %q：%w", req.Model, req.Effort, err)
	}
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(resp.Text)
	switch {
	case resp.StopReason == rules.StopMaxTokens || text == "":
		return "", fmt.Errorf("这份摘要用不了，已经丢弃：模型 %s，档位 %q，停止原因 %s", req.Model, req.Effort, resp.StopReason)
	case resp.StopReason != rules.StopEnd:
		return "", fmt.Errorf("摘要没有正常结束，停止原因是 %s", resp.StopReason)
	}
	return rules.ReplaceNUL(text), nil
}
