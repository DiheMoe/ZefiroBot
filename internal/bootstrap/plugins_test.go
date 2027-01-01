package bootstrap

import (
	"log/slog"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestTheToolsOfEveryInstalledPluginPassTheStartupCheck(t *testing.T) {
	d := pluginDeps{messenger: func(string) plugin.Messenger { return nil }, logger: slog.New(slog.DiscardHandler)}
	var plugins []plugin.Plugin
	for _, p := range installedPlugins {
		plugins = append(plugins, p.build(d))
	}
	agent.New(agent.Deps{Plugins: plugins})
}
