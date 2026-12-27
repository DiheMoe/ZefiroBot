package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

type AgentSettings struct {
	pool *pgxpool.Pool
	q    *query.Queries
}

func NewAgentSettings(pool *pgxpool.Pool) *AgentSettings {
	return &AgentSettings{pool: pool, q: query.New(pool)}
}

func (a *AgentSettings) Settings(ctx context.Context) (port.Settings, error) {
	row, err := a.q.GetSettings(ctx)
	if err != nil {
		return port.Settings{}, fmt.Errorf("读取 Agent 的设置：%w", err)
	}
	return settingsOf(row), nil
}

func settingsOf(row query.GetSettingsRow) port.Settings {
	return port.Settings{
		Main:           modelSettingOf(row.ProviderID, row.Model, row.ModelContextWindow, row.ModelMaxOutput, row.ModelEfforts, row.ModelVerified),
		Compaction:     modelSettingOf(row.CompactionProviderID, row.CompactionModel, row.CompactionContextWindow, row.CompactionMaxOutput, row.CompactionEfforts, row.CompactionVerified),
		Fallback:       modelSettingOf(row.FallbackProviderID, row.FallbackModel, row.FallbackContextWindow, row.FallbackMaxOutput, row.FallbackEfforts, row.FallbackVerified),
		Effort:         agent.Effort(deref(row.Effort)),
		PersonaID:      deref(row.PersonaID),
		ContextLimit:   int(row.BudgetTokens),
		KeepTokens:     int(row.KeepTokens),
		PersonalBudget: (*agent.MicroUSD)(row.PersonalBudgetMicroUsd),
		GlobalBudget:   (*agent.MicroUSD)(row.GlobalBudgetMicroUsd),
		MemoryDigest:   row.MemoryDigest,
		Image:          imageSettingOf(row.ImageProviderID, row.ImageModel),
	}
}

// 没有选过时 image_model 里是这一列的默认值，不能当成选了它。
func imageSettingOf(providerID *int64, model string) port.ImageSetting {
	if providerID == nil {
		return port.ImageSetting{}
	}
	return port.ImageSetting{ProviderID: *providerID, Model: agent.ImageModel(model)}
}

func modelSettingOf(providerID *int64, model *string, contextWindow, maxOutput *int64, efforts []string, verified bool) port.ModelSetting {
	c := port.ModelSetting{ProviderID: deref(providerID), Model: deref(model), ContextWindow: deref(contextWindow), MaxOutput: deref(maxOutput), Verified: verified}
	if efforts != nil {
		c.Efforts = make([]agent.Effort, len(efforts))
		for i, e := range efforts {
			c.Efforts[i] = agent.Effort(e)
		}
	}
	return c
}

func effortsOf(c port.ModelSetting) []string {
	if c.Efforts == nil {
		return nil
	}
	efforts := make([]string, len(c.Efforts))
	for i, e := range c.Efforts {
		efforts[i] = string(e)
	}
	return efforts
}

func (a *AgentSettings) UpdateSettings(ctx context.Context, change func(*port.Settings) error) (port.Settings, error) {
	var s port.Settings
	var refused error
	err := inTx(ctx, a.pool, func(q *query.Queries) error {
		row, err := q.LockSettings(ctx)
		if err != nil {
			return err
		}
		s = settingsOf(query.GetSettingsRow(row))
		if refused = change(&s); refused != nil {
			return refused
		}
		return q.SaveSettings(ctx, saveSettingsParams(s))
	})
	switch {
	case refused != nil:
		return port.Settings{}, refused
	case err != nil:
		return port.Settings{}, fmt.Errorf("修改 Agent 的设置：%w", err)
	}
	return s, nil
}

func saveSettingsParams(s port.Settings) query.SaveSettingsParams {
	return query.SaveSettingsParams{
		ProviderID:              nonZero(s.Main.ProviderID),
		Model:                   nonZero(s.Main.Model),
		ModelContextWindow:      nonZero(s.Main.ContextWindow),
		ModelMaxOutput:          nonZero(s.Main.MaxOutput),
		ModelEfforts:            effortsOf(s.Main),
		ModelVerified:           s.Main.Verified,
		CompactionProviderID:    nonZero(s.Compaction.ProviderID),
		CompactionModel:         nonZero(s.Compaction.Model),
		CompactionContextWindow: nonZero(s.Compaction.ContextWindow),
		CompactionMaxOutput:     nonZero(s.Compaction.MaxOutput),
		CompactionEfforts:       effortsOf(s.Compaction),
		CompactionVerified:      s.Compaction.Verified,
		FallbackProviderID:      nonZero(s.Fallback.ProviderID),
		FallbackModel:           nonZero(s.Fallback.Model),
		FallbackContextWindow:   nonZero(s.Fallback.ContextWindow),
		FallbackMaxOutput:       nonZero(s.Fallback.MaxOutput),
		FallbackEfforts:         effortsOf(s.Fallback),
		FallbackVerified:        s.Fallback.Verified,
		Effort:                  nonZero(string(s.Effort)),
		PersonaID:               nonZero(s.PersonaID),
		BudgetTokens:            int32(s.ContextLimit),
		KeepTokens:              int32(s.KeepTokens),
		PersonalBudgetMicroUsd:  (*int64)(s.PersonalBudget),
		GlobalBudgetMicroUsd:    (*int64)(s.GlobalBudget),
		MemoryDigest:            s.MemoryDigest,
		ImageProviderID:         nonZero(s.Image.ProviderID),
		ImageModel:              string(s.Image.Model),
	}
}

func (a *AgentSettings) Persona(ctx context.Context, id int64) (string, error) {
	text, err := a.q.GetPersona(ctx, id)
	if err != nil {
		return "", mapNotFound(err, "读取人设")
	}
	return text, nil
}

func (a *AgentSettings) AddPersona(ctx context.Context, text string, at time.Time) (int64, error) {
	id, err := a.q.InsertPersona(ctx, query.InsertPersonaParams{Text: text, CreatedAt: at})
	if err != nil {
		return 0, fmt.Errorf("保存人设：%w", err)
	}
	return id, nil
}
