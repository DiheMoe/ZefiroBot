package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type PluginAccess struct {
	q *query.Queries
}

func NewPluginAccess(pool *pgxpool.Pool) *PluginAccess {
	return &PluginAccess{q: query.New(pool)}
}

func (a *PluginAccess) AccessState(ctx context.Context, workspace plugin.Workspace, pluginID string) (accessrules.State, error) {
	row, err := a.q.AccessState(ctx, query.AccessStateParams{
		PluginID:      pluginID,
		WorkspaceKind: string(workspace.Kind),
		WorkspaceID:   workspace.ID,
	})
	if err != nil {
		return accessrules.State{}, fmt.Errorf("读取插件 %s 的状态：%w", pluginID, err)
	}
	st := accessrules.State{GloballyDisabled: row.GloballyDisabled}
	if row.WorkspaceEnabled != nil {
		st.Setting = settingOf(*row.WorkspaceEnabled)
	}
	return st, nil
}

func (a *PluginAccess) WorkspaceSettings(ctx context.Context, workspace plugin.Workspace) (map[string]accessrules.Setting, error) {
	rows, err := a.q.WorkspaceSettings(ctx, query.WorkspaceSettingsParams{WorkspaceKind: string(workspace.Kind), WorkspaceID: workspace.ID})
	if err != nil {
		return nil, fmt.Errorf("读取工作区的插件设置：%w", err)
	}
	settings := make(map[string]accessrules.Setting, len(rows))
	for _, r := range rows {
		settings[r.PluginID] = settingOf(r.Enabled)
	}
	return settings, nil
}

func (a *PluginAccess) DisabledPlugins(ctx context.Context) (map[string]bool, error) {
	ids, err := a.q.DisabledPlugins(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取全局关闭的插件：%w", err)
	}
	disabled := make(map[string]bool, len(ids))
	for _, id := range ids {
		disabled[id] = true
	}
	return disabled, nil
}

func (a *PluginAccess) SetWorkspacePlugin(ctx context.Context, workspace plugin.Workspace, pluginID string, enabled bool, by string, at time.Time) error {
	err := a.q.SetWorkspacePlugin(ctx, query.SetWorkspacePluginParams{
		WorkspaceKind: string(workspace.Kind),
		WorkspaceID:   workspace.ID,
		PluginID:      pluginID,
		Enabled:       enabled,
		ActorOpenid:   by,
		UpdatedAt:     at,
	})
	if err != nil {
		return fmt.Errorf("保存插件 %s 在工作区里的设置：%w", pluginID, err)
	}
	return nil
}

func (a *PluginAccess) SetPluginDisabled(ctx context.Context, pluginID string, disabled bool, by string, at time.Time) error {
	var err error
	if disabled {
		err = a.q.DisablePlugin(ctx, query.DisablePluginParams{PluginID: pluginID, ActorOpenid: by, DisabledAt: at})
	} else {
		err = a.q.EnablePlugin(ctx, pluginID)
	}
	if err != nil {
		return fmt.Errorf("保存插件 %s 的全局开关：%w", pluginID, err)
	}
	return nil
}

func settingOf(enabled bool) accessrules.Setting {
	if enabled {
		return accessrules.On
	}
	return accessrules.Off
}

var _ port.PluginAccess = (*PluginAccess)(nil)
