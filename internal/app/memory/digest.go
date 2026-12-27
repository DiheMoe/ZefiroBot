package memory

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	digestPollEvery  = 30 * time.Second
	digestLease      = 15 * time.Minute
	digestTimeout    = 10 * time.Minute
	digestRetryAfter = 10 * time.Minute
	digestAttempts   = 3
	digestAfterPanic = 30 * time.Second
)

var errDigestOff = errors.New("自动整理记忆已经关掉了")

func DigestOf(settings port.Settings, entries []agentrules.Entry, firstKept int64, requester string) *port.Digest {
	if !settings.MemoryDigest {
		return nil
	}
	from, to, ok := agentrules.DigestRange(entries, firstKept)
	if !ok {
		return nil
	}
	return &port.Digest{From: from, To: to, RequesterID: requester}
}

func (su *SuperUser) MemoryDigest(ctx context.Context) (bool, error) {
	settings, err := su.s.d.Settings.Settings(ctx)
	return settings.MemoryDigest, err
}

func (su *SuperUser) SetMemoryDigest(ctx context.Context, on bool) error {
	_, err := su.s.d.Settings.UpdateSettings(ctx, func(settings *port.Settings) error {
		settings.MemoryDigest = on
		return nil
	})
	if err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户开关了自动整理记忆", "actor_openid", plugin.ShortID(su.actor.ID), "on", on)
	return nil
}

func (s *Service) Run(ctx context.Context) {
	for {
		wait := s.digestRecovering(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// 一次 panic 只算这一次整理失败，不恢复的话整个 serve 退出，连带打断这个副本上正在回答的 Agent。
// panic 以后等 digestAfterPanic 再领取，立即重来的话每次都 panic 的工作会空转。
func (s *Service) digestRecovering(ctx context.Context) (wait time.Duration) {
	defer func() {
		if v := recover(); v != nil {
			s.d.Logger.ErrorContext(ctx, "整理记忆时发生 panic", "error", fmt.Sprint(v), "stack", string(debug.Stack()))
			wait = digestAfterPanic
		}
	}()
	return s.DigestMemories(ctx)
}

func (s *Service) DigestMemories(ctx context.Context) time.Duration {
	claimCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	job, ok, err := s.d.Digests.ClaimDigest(claimCtx, digestLease)
	cancel()
	switch {
	case err != nil:
		if ctx.Err() == nil {
			s.d.Logger.WarnContext(ctx, "领取整理记忆的工作失败", "error", err)
		}
		return digestPollEvery
	case !ok:
		return digestPollEvery
	}
	log := s.d.Logger.With("workspace_kind", string(job.Workspace.Kind), "workspace_id", job.Workspace.ID, "digest_id", job.ID, "attempts", job.Attempts)
	err = fmt.Errorf("前 %d 次领取以后都没有做完", digestAttempts)
	if job.Attempts <= digestAttempts {
		digestCtx, cancel := context.WithTimeout(ctx, digestTimeout)
		err = s.digestJob(digestCtx, job)
		cancel()
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	switch {
	case err == nil, errors.Is(err, errDigestOff):
		err = s.d.Digests.DeleteDigest(writeCtx, job.ID)
	case ctx.Err() != nil:
		err = s.d.Digests.ReleaseDigest(writeCtx, job.ID)
	case job.Attempts < digestAttempts:
		log.WarnContext(ctx, "整理记忆失败，过一会儿重试", "error", err)
		err = s.d.Digests.RetryDigest(writeCtx, job.ID, digestRetryAfter)
	default:
		log.WarnContext(ctx, "整理记忆失败的次数到了上限，丢掉这项工作", "error", err)
		err = s.d.Digests.DeleteDigest(writeCtx, job.ID)
	}
	if err != nil {
		log.WarnContext(ctx, "更新整理记忆的工作失败，过了租约会再做一次", "error", err)
	}
	if ctx.Err() != nil {
		return digestPollEvery
	}
	return 0
}

// 个人记忆的花费记在被整理的人名下，群记忆的记在让这段条目离开上下文的人名下。
func (s *Service) digestJob(ctx context.Context, job port.DigestJob) error {
	entries, err := s.d.Conversation.EntriesBetween(ctx, job.Workspace, job.From, job.To)
	if err != nil {
		return err
	}
	inputs, err := s.digestInputs(ctx, job.Workspace, entries)
	if err != nil {
		return err
	}
	for _, in := range inputs {
		if slices.Contains(job.Done, in.Key()) {
			continue
		}
		requester := in.Subject
		if in.Scope == agentrules.GroupMemory {
			requester = job.RequesterID
		}
		if err := s.digest(ctx, job.Workspace, entries, in.Key(), requester); err != nil {
			return err
		}
		if err := s.d.Digests.MarkDigested(ctx, job.ID, in.Key()); err != nil {
			return err
		}
	}
	return nil
}

// 下限和谁关闭了个人记忆每次用之前都重新读，工作做到一半时有人删掉记忆或者关闭个人记忆，后面的对象照样看得到。
func (s *Service) digestInputs(ctx context.Context, workspace plugin.Workspace, entries []agentrules.Entry) ([]agentrules.DigestInput, error) {
	floors, err := s.d.Memories.DigestFloors(ctx, workspace, agentrules.DigestSpeakers(entries))
	if err != nil {
		return nil, err
	}
	return agentrules.DigestInputs(workspace, entries, floors), nil
}

func (s *Service) digestInput(ctx context.Context, workspace plugin.Workspace, entries []agentrules.Entry, key string) (in agentrules.DigestInput, ok bool, err error) {
	inputs, err := s.digestInputs(ctx, workspace, entries)
	i := slices.IndexFunc(inputs, func(c agentrules.DigestInput) bool { return c.Key() == key })
	if err != nil || i < 0 {
		return agentrules.DigestInput{}, false, err
	}
	return inputs[i], true, nil
}

// 每次请求之前和写入之前都读一次开关，关掉了就返回 errDigestOff，这项工作随之删掉。
// 所以关掉以后，正在做的工作不再请求和写入，已经记下的工作被领取时直接删掉。
func (s *Service) digestSettings(ctx context.Context) (port.Settings, error) {
	settings, err := s.d.Settings.Settings(ctx)
	if err != nil {
		return port.Settings{}, err
	}
	if !settings.MemoryDigest {
		return port.Settings{}, errDigestOff
	}
	return settings, nil
}

// 模型暂时不可用时整项工作稍后重试，不换备用模型。
// 模型的输出解析不了时丢掉这一次的结果，不重试，同样的输入多半还会得到同样的输出。
// 写入之前再读一次下限，请求发出以后有人删掉记忆或者关闭个人记忆，材料就和请求时不同了，这次的结果不写。
func (s *Service) digest(ctx context.Context, workspace plugin.Workspace, entries []agentrules.Entry, key, requester string) error {
	settings, err := s.digestSettings(ctx)
	if err != nil {
		return err
	}
	in, ok, err := s.digestInput(ctx, workspace, entries, key)
	if err != nil || !ok {
		return err
	}
	if skip, err := s.d.LLM.OverBudget(ctx, settings, requester); err != nil || skip {
		return err
	}
	existing, err := s.existingMemories(ctx, workspace, in)
	if err != nil || agentrules.DigestFull(workspace, in, existing) {
		return err
	}
	text := agentrules.DigestText(workspace, in, existing)
	req, resp, err := s.ask(ctx, settings, workspace, requester, digestPrompt, text)
	if err != nil {
		return err
	}
	notes, err := agentrules.ParseDigest(resp.Text)
	if err != nil {
		s.warn(ctx, workspace, "整理记忆的输出用不了，丢掉这一次的结果", fmt.Errorf("模型 %s，停止原因 %s：%w", req.Model, resp.StopReason, err))
		s.d.Logger.DebugContext(ctx, "用不了的整理记忆的输出", "output", resp.Text)
		return nil
	}
	if _, err := s.digestSettings(ctx); err != nil {
		return err
	}
	if now, ok, err := s.digestInput(ctx, workspace, entries, key); err != nil || !ok || !slices.Equal(now.Said, in.Said) {
		if err == nil {
			s.d.Logger.DebugContext(ctx, "整理期间有人删掉记忆或者关闭了个人记忆，这次的结果不写", "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID)
		}
		return err
	}
	written := 0
	for _, note := range notes {
		if written == agentrules.DigestWrites {
			break
		}
		err := s.saveDigested(ctx, workspace, in, note)
		switch {
		case err == nil:
			written++
		case refused(err):
			s.d.Logger.DebugContext(ctx, "整理出的一条记忆没有写下", "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID,
				"content", note.Content, "replace", note.Replace, "reason", err.Error())
		default:
			return err
		}
	}
	return nil
}

func (s *Service) ask(ctx context.Context, settings port.Settings, workspace plugin.Workspace, requester, system, text string) (port.LLMRequest, port.LLMResponse, error) {
	m, ok := s.d.LLM.CompactionFits(ctx, settings, workspace, system, text)
	if !ok {
		var err error
		if m, err = s.d.LLM.Resolve(ctx, settings.Main, settings.Effort); err != nil {
			return port.LLMRequest{}, port.LLMResponse{}, err
		}
	}
	req, err := m.OneShotRequest(system, text)
	if err != nil {
		return port.LLMRequest{}, port.LLMResponse{}, err
	}
	started := time.Now()
	resp, err := m.Complete(ctx, req)
	s.d.LLM.RecordCall(ctx, m, req, resp, port.PurposeDigest, started, llm.Billing{Workspace: workspace, RequesterID: requester, GlobalBudget: settings.GlobalBudget})
	return req, resp, err
}

func (s *Service) existingMemories(ctx context.Context, workspace plugin.Workspace, in agentrules.DigestInput) ([]agentrules.Memory, error) {
	if in.Scope == agentrules.GroupMemory {
		return s.d.Memories.GroupMemories(ctx, workspace)
	}
	return s.d.Memories.PersonMemories(ctx, []string{in.Subject})
}

func (s *Service) saveDigested(ctx context.Context, workspace plugin.Workspace, in agentrules.DigestInput, note agentrules.DigestNote) error {
	m, err := in.Memory(workspace, note, time.Now())
	if err != nil {
		return err
	}
	m.ID, err = s.d.Memories.SaveMemory(ctx, m, note.Replace, func(existing []agentrules.Memory, optedOut bool) error {
		return agentrules.CheckDigest(existing, m, note.Replace, optedOut)
	})
	if err != nil {
		return err
	}
	s.logMemory(ctx, "记下了一条记忆", m, agentrules.FromDigest, "")
	if note.Replace != 0 {
		s.logMemory(ctx, "删除了一条记忆", agentrules.Memory{ID: note.Replace, Scope: m.Scope, Workspace: m.Workspace, Subject: m.Subject}, agentrules.FromDigest, "")
	}
	return nil
}
