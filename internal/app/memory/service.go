package memory

import (
	"context"
	"log/slog"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// Agent 在持有工作区的租约时调用 Snapshot 和 Recall，所以它们的存储调用都套 storeTimeout。
// 否则一次调用卡住时，这个工作区会一直被那次运行占着，别的副本接不了手。
const storeTimeout = 5 * time.Second

type Deps struct {
	Memories     port.Memories
	Digests      port.MemoryDigests
	Conversation port.EntryReader
	Settings     port.SettingsStore
	LLM          *llm.Service
	Logger       *slog.Logger
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	return &Service{d: d}
}

func (s *Service) warn(ctx context.Context, workspace plugin.Workspace, msg string, err error) {
	s.d.Logger.WarnContext(ctx, msg, "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "error", err)
}

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}

// 记忆的内容是用户的个人信息，所以不写进 Info 日志。
func (s *Service) logMemory(ctx context.Context, msg string, m agentrules.Memory, source agentrules.MemorySource, actorID string) {
	attrs := []any{"workspace_kind", string(m.Workspace.Kind), "workspace_id", m.Workspace.ID, "scope", string(m.Scope), "source", string(source), "memory_id", m.ID}
	if m.Subject != "" {
		attrs = append(attrs, "openid", plugin.ShortID(m.Subject))
	}
	if actorID != "" && actorID != m.Subject {
		attrs = append(attrs, "actor_openid", plugin.ShortID(actorID))
	}
	s.d.Logger.InfoContext(ctx, msg, attrs...)
}
