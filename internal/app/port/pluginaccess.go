package port

import (
	"context"
	"time"

	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type PluginAccess interface {
	AccessState(ctx context.Context, workspace plugin.Workspace, pluginID string) (accessrules.State, error)
	WorkspaceSettings(ctx context.Context, workspace plugin.Workspace) (map[string]accessrules.Setting, error)
	DisabledPlugins(ctx context.Context) (map[string]bool, error)
	SetWorkspacePlugin(ctx context.Context, workspace plugin.Workspace, pluginID string, enabled bool, by string, at time.Time) error
	SetPluginDisabled(ctx context.Context, pluginID string, disabled bool, by string, at time.Time) error
}
