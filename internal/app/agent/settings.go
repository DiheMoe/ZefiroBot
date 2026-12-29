package agent

import (
	"context"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func (su *SuperUser) Persona(ctx context.Context) (string, error) {
	settings, err := su.s.d.Settings.Settings(ctx)
	if err != nil || settings.PersonaID == 0 {
		return "", err
	}
	return su.s.d.Settings.Persona(ctx, settings.PersonaID)
}

// 每次插入新的一行人设，因为旧的那一行还被已有的段引用，不能改也不能删。
func (su *SuperUser) SetPersona(ctx context.Context, text string) error {
	if err := rules.CheckPersona(text); err != nil {
		return err
	}
	var personaID int64
	var err error
	if text != "" {
		if personaID, err = su.s.d.Settings.AddPersona(ctx, text, time.Now()); err != nil {
			return err
		}
	}
	_, err = su.s.d.Settings.UpdateSettings(ctx, func(settings *port.Settings) error {
		settings.PersonaID = personaID
		return nil
	})
	if err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户换了人设", "actor_openid", plugin.ShortID(su.actor.ID), "persona_id", personaID)
	return nil
}

func (su *SuperUser) ContextLimits(ctx context.Context) (limit, keep int, err error) {
	settings, err := su.s.d.Settings.Settings(ctx)
	if err != nil {
		return 0, 0, err
	}
	return settings.ContextLimit, settings.KeepTokens, nil
}

func (su *SuperUser) SetContextLimits(ctx context.Context, limit, keep int) error {
	if err := rules.CheckContextLimits(limit, keep); err != nil {
		return err
	}
	_, err := su.s.d.Settings.UpdateSettings(ctx, func(settings *port.Settings) error {
		settings.ContextLimit, settings.KeepTokens = limit, keep
		return nil
	})
	if err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户设置了上下文的上限", "actor_openid", plugin.ShortID(su.actor.ID), "budget_tokens", limit, "keep_tokens", keep)
	return nil
}

type ToolKeyView struct {
	Tool          string
	Service       string
	KeyLast4      string
	KeyUnreadable bool
}

func (su *SuperUser) ToolKeys(ctx context.Context) ([]ToolKeyView, error) {
	keys, err := su.s.d.ToolKeys.ToolKeys(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]ToolKeyView, len(keys))
	for i, k := range keys {
		views[i] = ToolKeyView{Tool: k.Tool, Service: k.Service, KeyLast4: k.KeyLast4, KeyUnreadable: k.KeyUnreadable}
	}
	return views, nil
}

func (su *SuperUser) SetToolKey(ctx context.Context, tool, service, key string) error {
	if !su.s.runsOn(tool, service) {
		return ErrToolService
	}
	if err := rules.CheckAPIKey(key); err != nil {
		return err
	}
	if err := su.s.d.ToolKeys.SaveToolKey(ctx, tool, service, key); err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户设置了工具的 key", "actor_openid", plugin.ShortID(su.actor.ID), "tool", tool, "service", service)
	return nil
}

func (s *Service) runsOn(tool, service string) bool {
	var ok bool
	switch tool {
	case rules.WebSearchTool:
		_, ok = s.d.Search[service]
	case rules.DeployWebsiteTool:
		_, ok = s.d.WebsiteHosts[service]
	case rules.CodeHostWriteTool:
		_, ok = s.d.CodeHosts[service]
	}
	return ok
}

func (su *SuperUser) DeleteToolKey(ctx context.Context, tool string) error {
	err := su.s.d.ToolKeys.DeleteToolKey(ctx, tool)
	if errors.Is(err, port.ErrNotFound) {
		return ErrNoToolKey
	}
	if err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户清除了工具的 key", "actor_openid", plugin.ShortID(su.actor.ID), "tool", tool)
	return nil
}
