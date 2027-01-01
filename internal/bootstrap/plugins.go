package bootstrap

import (
	"context"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/in/qq"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/dice"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/exchange/currencyapi"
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
	"github.com/DiheMoe/ZefiroBot/internal/plugin/steam"
	steampg "github.com/DiheMoe/ZefiroBot/internal/plugin/steam/postgres"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/steam/webapi"
)

// messenger 的参数要传插件自己的标识，因为按钮的点击按这个标识交回插件。
type pluginDeps struct {
	pool      *pgxpool.Pool
	messenger func(pluginID string) plugin.Messenger
	nicknames plugin.Nicknames
	keys      port.PluginKeys
	logger    *slog.Logger
}

type installedPlugin struct {
	build      func(d pluginDeps) plugin.Plugin
	migrations fs.FS
}

var installedPlugins = []installedPlugin{
	{build: func(pluginDeps) plugin.Plugin { return dice.New() }},
	{build: func(d pluginDeps) plugin.Plugin {
		return exchange.New(exchangepg.New(d.pool), currencyapi.New(), d.logger.With("plugin", exchange.ID))
	}, migrations: exchangepg.Migrations},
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
	{build: func(d pluginDeps) plugin.Plugin {
		logger := d.logger.With("plugin", steam.ID)
		return steam.New(webapi.New(pluginAPIKeys{store: d.keys, pluginID: steam.ID}, logger), steampg.New(d.pool), d.messenger(steam.ID), logger)
	}, migrations: steampg.Migrations},
}

type pluginAPIKeys struct {
	store    port.PluginKeys
	pluginID string
}

func (k pluginAPIKeys) APIKeys(ctx context.Context) ([]plugin.APIKey, error) {
	saved, err := k.store.PluginKeys(ctx, k.pluginID)
	var keys []plugin.APIKey
	for _, key := range saved {
		if !key.Unreadable {
			keys = append(keys, key.APIKey)
		}
	}
	return keys, err
}

func (k pluginAPIKeys) SetRefused(ctx context.Context, key plugin.APIKey) error {
	return k.store.SetPluginKeyRefused(ctx, k.pluginID, key)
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
