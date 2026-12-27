package memory

import (
	"context"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var ErrNoMemory = refusal.New(refusal.NotFound, "记忆不存在，或你没有权限管理")

// 群里 Memories 总是空的，只有条数，因为群里的人都看得到回复，而个人记忆可能是在私聊或者别的群里记下的。
type MyMemories struct {
	Count    int
	Memories []agentrules.Memory
	OptedOut bool
}

func (s *Service) MyMemories(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor) (MyMemories, error) {
	memories, optedOut, err := s.memoriesOf(ctx, actor.ID)
	if err != nil {
		return MyMemories{}, err
	}
	mine := MyMemories{Count: len(memories), OptedOut: optedOut}
	if workspace.Kind == plugin.Private {
		mine.Memories = memories
	}
	return mine, nil
}

func (s *Service) memoriesOf(ctx context.Context, subject string) ([]agentrules.Memory, bool, error) {
	memories, err := s.d.Memories.PersonMemories(ctx, []string{subject})
	if err != nil {
		return nil, false, err
	}
	optedOut, err := s.d.Memories.OptedOut(ctx, subject)
	return memories, optedOut, err
}

// 先按范围要求的最低级别检查，这一步和记忆存不存在无关，所以被拒绝的人看不出有没有这条记忆。
func (s *Service) ForgetMemory(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, scope agentrules.MemoryScope, id int64) error {
	if scope == agentrules.GroupMemory {
		if err := requireGroupAdmin(workspace, actor); err != nil {
			return err
		}
	}
	return s.forget(ctx, id, actor, agentrules.FromCommand, func(m agentrules.Memory) bool {
		return m.Scope == scope && agentrules.MayManage(workspace, actor, m)
	})
}

func requireGroupAdmin(workspace plugin.Workspace, actor plugin.Actor) error {
	if workspace.Kind != plugin.Group {
		return accessrules.ErrGroupOnly
	}
	return plugin.Require(plugin.WorkspaceAdmin, workspace, actor)
}

func (s *Service) forget(ctx context.Context, id int64, actor plugin.Actor, source agentrules.MemorySource, allowed func(agentrules.Memory) bool) error {
	found, err := s.d.Memories.MemoriesByID(ctx, []int64{id})
	if err != nil {
		return err
	}
	if len(found) == 0 || !allowed(found[0]) {
		return ErrNoMemory
	}
	deleted, err := s.d.Memories.DeleteMemory(ctx, id, time.Now())
	if errors.Is(err, port.ErrNotFound) {
		return ErrNoMemory
	}
	if err != nil {
		return err
	}
	s.logMemory(ctx, "删除了一条记忆", deleted, source, actor.ID)
	return nil
}

func (s *Service) ClearMyMemories(ctx context.Context, actor plugin.Actor) (int, error) {
	cleared, err := s.d.Memories.ClearMemories(ctx, actor.ID, time.Now())
	for _, m := range cleared {
		s.logMemory(ctx, "删除了一条记忆", m, agentrules.FromCommand, actor.ID)
	}
	return len(cleared), err
}

func (s *Service) TurnMemoryOff(ctx context.Context, actor plugin.Actor) error {
	deleted, err := s.d.Memories.OptOut(ctx, actor.ID, time.Now())
	if err != nil {
		return err
	}
	for _, m := range deleted {
		s.logMemory(ctx, "删除了一条记忆", m, agentrules.FromCommand, actor.ID)
	}
	s.d.Logger.InfoContext(ctx, "有人关闭了个人记忆", "openid", plugin.ShortID(actor.ID))
	return nil
}

func (s *Service) TurnMemoryOn(ctx context.Context, actor plugin.Actor) error {
	if err := s.d.Memories.OptIn(ctx, actor.ID, time.Now()); err != nil {
		return err
	}
	s.d.Logger.InfoContext(ctx, "有人开启了个人记忆", "openid", plugin.ShortID(actor.ID))
	return nil
}

func (s *Service) GroupMemories(ctx context.Context, workspace plugin.Workspace) ([]agentrules.Memory, error) {
	if workspace.Kind != plugin.Group {
		return nil, accessrules.ErrGroupOnly
	}
	return s.d.Memories.GroupMemories(ctx, workspace)
}

func (su *SuperUser) PersonMemories(ctx context.Context, subject string) ([]agentrules.Memory, bool, error) {
	return su.s.memoriesOf(ctx, subject)
}

// 超级用户用命令也只能删自己的个人记忆，删别人的只走这里。
func (su *SuperUser) ForgetPersonMemory(ctx context.Context, subject string, id int64) error {
	return su.s.forget(ctx, id, su.actor, agentrules.FromCommand, func(m agentrules.Memory) bool {
		return m.Scope == agentrules.PersonMemory && m.Subject == subject
	})
}

func (s *Service) AddMyMemory(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, nickname, content string) (int64, error) {
	m, err := s.addMemory(ctx, agentrules.Memory{Scope: agentrules.PersonMemory, Workspace: workspace, Subject: actor.ID, Source: agentrules.FromCommand}, 0, actor, nickname, content)
	return m.ID, err
}

func (s *Service) AddGroupMemory(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, nickname, content string) (int64, error) {
	if err := requireGroupAdmin(workspace, actor); err != nil {
		return 0, err
	}
	m, err := s.addMemory(ctx, agentrules.Memory{Scope: agentrules.GroupMemory, Workspace: workspace, Source: agentrules.FromCommand}, 0, actor, nickname, content)
	return m.ID, err
}

func (su *SuperUser) GlobalMemories(ctx context.Context) ([]agentrules.Memory, error) {
	return su.s.d.Memories.GlobalMemories(ctx)
}

func (su *SuperUser) AddGlobalMemory(ctx context.Context, nickname, content string) (int64, error) {
	m, err := su.s.addMemory(ctx, agentrules.Memory{Scope: agentrules.GlobalMemory, Source: agentrules.FromCommand}, 0, su.actor, nickname, content)
	return m.ID, err
}

func (su *SuperUser) ForgetGlobalMemory(ctx context.Context, id int64) error {
	return su.s.forget(ctx, id, su.actor, agentrules.FromCommand, func(m agentrules.Memory) bool { return m.Scope == agentrules.GlobalMemory })
}

// addMemory 不检查权限，调用方要先检查 actor 能不能写 m。
// replace 不为 0 时换掉这一条，它和 m 不在同一组记忆里时返回 ErrMemoryReplace。
func (s *Service) addMemory(ctx context.Context, m agentrules.Memory, replace int64, actor plugin.Actor, nickname, content string) (agentrules.Memory, error) {
	content, err := agentrules.CleanMemory(content)
	if err != nil {
		return agentrules.Memory{}, err
	}
	if m.Source == agentrules.FromTool && agentrules.Sensitive(content) {
		return agentrules.Memory{}, agentrules.ErrSensitive
	}
	m.Content, m.AuthorID, m.AuthorName, m.CreatedAt = content, actor.ID, nickname, time.Now()
	m.ID, err = s.d.Memories.SaveMemory(ctx, m, replace, func(existing []agentrules.Memory, optedOut bool) error {
		return agentrules.CheckMemoryLimits(existing, m, replace, optedOut)
	})
	if err != nil {
		return agentrules.Memory{}, err
	}
	s.logMemory(ctx, "记下了一条记忆", m, m.Source, actor.ID)
	if replace != 0 {
		s.logMemory(ctx, "删除了一条记忆", agentrules.Memory{ID: replace, Scope: m.Scope, Workspace: m.Workspace, Subject: m.Subject}, m.Source, actor.ID)
	}
	return m, nil
}

func actorIDs(actors []plugin.Actor) []string {
	ids := make([]string, len(actors))
	for i, a := range actors {
		ids[i] = a.ID
	}
	return ids
}
