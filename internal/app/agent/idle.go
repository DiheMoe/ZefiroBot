package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// nextSeq 是刚回答完时下一条条目的序号，expires 是对话的提示缓存过期的时间。
type idleConversation struct {
	workspace   plugin.Workspace
	nextSeq     int64
	requesterID string
	expires     time.Time
}

// 只记在内存里，丢了也只是这段对话下次请求时不压缩，多花一点钱。
func (s *Service) becomesIdle(c idleConversation) {
	select {
	case s.idle <- c:
	default:
	}
}

func (s *Service) compactIdle(ctx context.Context, c idleConversation) {
	err := s.foldIdle(ctx, c)
	if err != nil && !errors.Is(err, port.ErrConflict) && !errors.Is(err, ErrDisabled) && ctx.Err() == nil {
		s.warn(ctx, c.workspace, "闲置以后的压缩失败，保留原来的对话", err)
	}
}

// 缓存过期以后，下一次请求要重写整段对话，所以趁没有人说话先把较早的几轮写成摘要。
// 写完摘要才获取租约，这几秒里来的输入照常回答，它的条目占了 c.nextSeq，这份摘要就写不进去。
// 只用压缩模型写，因为用回答的模型写一份摘要，花的钱不比省下的少。
func (s *Service) foldIdle(ctx context.Context, c idleConversation) error {
	ctx, cancel := context.WithTimeout(ctx, compactTimeout)
	defer cancel()
	if err := s.requireEnabled(ctx, c.workspace); err != nil {
		return err
	}
	settings, err := s.d.Settings.Settings(ctx)
	if err != nil || settings.Compaction.Model == "" {
		return err
	}
	if over, err := s.d.LLM.OverBudget(ctx, settings, c.requesterID); err != nil || over {
		return err
	}
	entries, err := s.d.Conversation.Segment(ctx, c.workspace)
	if err != nil || rules.NextSeq(entries) != c.nextSeq {
		return err
	}
	pruned, ok := rules.Prune(entries, c.nextSeq, time.Now(), 0)
	if !ok {
		return nil
	}
	fold, firstKept, _ := rules.Cut(append(entries, rules.Entry{Seq: c.nextSeq, Start: &pruned}), settings.KeepTokens)
	transcript := rules.Transcript(fold)
	// 摘要自己也有一千个 token 左右，折掉的太少就省不下什么。
	if rules.EstimateTokens(transcript) < settings.KeepTokens/2 {
		return nil
	}
	m, err := s.resolve(ctx, settings.Compaction, "")
	if err != nil {
		return fmt.Errorf("读取压缩模型：%w", err)
	}
	billing := llm.Billing{Workspace: c.workspace, RequesterID: c.requesterID, GlobalBudget: settings.GlobalBudget}
	summary, err := s.summarizeWith(ctx, m, summaryInput(pruned.Summary, transcript), billing)
	if err != nil {
		return err
	}
	token, ok, err := s.d.Leases.Acquire(ctx, c.workspace, leaseTTL)
	if err != nil || !ok {
		return err
	}
	defer func() {
		s.release(ctx, c.workspace, token)
		// 占着租约时进队的输入，它们的 Drain 拿不到租约就结束了，放掉租约以后再处理一次。
		s.wakeUp(ctx, c.workspace)
	}()
	seg := &segment{holder: &leaseHolder{s: s, workspace: c.workspace, token: token}, entries: entries, nextSeq: c.nextSeq}
	return seg.startSegment(ctx, rules.Start{Summary: summary, FirstKept: firstKept, PrunedBefore: pruned.PrunedBefore}, settings, c.requesterID)
}
