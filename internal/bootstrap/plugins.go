package bootstrap

import (
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/in/qq"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/dice"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange/bankofchina"
	exchangepg "github.com/DiheMoe/ZefiroBot/internal/plugin/exchange/postgres"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/imagesearch"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/imagesearch/saucenao"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/imagesearch/tracemoe"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/lottery"
	lotterypg "github.com/DiheMoe/ZefiroBot/internal/plugin/lottery/postgres"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/qa"
	qapg "github.com/DiheMoe/ZefiroBot/internal/plugin/qa/postgres"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/reminder"
	reminderpg "github.com/DiheMoe/ZefiroBot/internal/plugin/reminder/postgres"
)

// messenger 的参数要传插件自己的标识，因为按钮的点击按这个标识交回插件。
type pluginDeps struct {
	pool      *pgxpool.Pool
	messenger func(pluginID string) plugin.Messenger
	nicknames plugin.Nicknames
	logger    *slog.Logger
}

type installedPlugin struct {
	build      func(d pluginDeps) plugin.Plugin
	migrations fs.FS
}

var installedPlugins = []installedPlugin{
	{build: func(pluginDeps) plugin.Plugin { return dice.New() }},
	{build: func(d pluginDeps) plugin.Plugin { return exchange.New(exchangepg.New(d.pool), bankofchina.New()) }, migrations: exchangepg.Migrations},
	{build: func(d pluginDeps) plugin.Plugin {
		return reminder.New(reminderpg.New(d.pool), d.messenger(reminder.ID))
	}, migrations: reminderpg.Migrations},
	{build: func(d pluginDeps) plugin.Plugin {
		return lottery.New(lotterypg.New(d.pool), d.messenger(lottery.ID), d.nicknames, d.logger.With("plugin", lottery.ID))
	}, migrations: lotterypg.Migrations},
	{build: func(d pluginDeps) plugin.Plugin { return qa.New(qapg.New(d.pool)) }, migrations: qapg.Migrations},
	{build: func(d pluginDeps) plugin.Plugin {
		return imagesearch.New(saucenao.New(), tracemoe.New(), d.logger.With("plugin", imagesearch.ID))
	}},
}

func loadPlugins(d pluginDeps) (*accessrules.Installed, []plugin.Plugin, []postgres.MigrationSet) {
	plugins := make([]plugin.Plugin, 0, len(installedPlugins))
	descriptors := []plugin.Descriptor{agent.Descriptor}
	commands := qq.PlatformCommands()
	sets := []postgres.MigrationSet{postgres.PlatformMigrations}
	for _, p := range installedPlugins {
		built := p.build(d)
		plugins = append(plugins, built)
		descriptors = append(descriptors, built.Descriptor)
		for _, c := range built.Commands {
			commands = append(commands, c.Names...)
		}
		if p.migrations != nil {
			sets = append(sets, postgres.PluginMigrations(built.Descriptor.ID, p.migrations))
		}
	}
	return accessrules.NewInstalled(descriptors, commands), plugins, sets
}
