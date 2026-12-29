package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/objectstore"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/envvar"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const migrateTimeout = 5 * time.Minute

func runMigrate(base *slog.Logger) error {
	env := envvar.New(os.Getenv)
	cfg := loadDatabaseConfig(env)
	storage := loadObjectStorage(env)
	if err := env.Err(); err != nil {
		return err
	}
	limitMigratePool(cfg)
	logger := base.With("component", "migrate")
	signals, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stopSignals()
	context.AfterFunc(signals, stopSignals)
	ctx, cancel := context.WithTimeout(signals, migrateTimeout)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("创建 PostgreSQL 连接池：%w", err)
	}
	defer pool.Close()
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	// 迁移不运行插件，所以发消息和查昵称的端口都是 nil，插件的 New 不能调用它们。
	_, _, sets := loadPlugins(pluginDeps{pool: pool, messenger: func(string) plugin.Messenger { return nil }, logger: logger})
	if err := postgres.Migrate(ctx, db, sets, logger); err != nil {
		return err
	}
	if storage != nil {
		store := objectstore.New(*storage)
		if err := store.SetExpiryRule(ctx, "zefiro-expiry", agent.ImageKeyPrefix, agent.ImageRetentionDays); err != nil {
			return err
		}
		logger.InfoContext(ctx, "已设置图片的过期规则", "days", agent.ImageRetentionDays)
		// bucket 可能和别的程序共用，没有启用下载链接时 downloads/ 下的对象不是机器人写的，不能让它们过期。
		if storage.PublicURL != "" {
			if err := store.SetExpiryRule(ctx, "zefiro-expiry-downloads", objectstore.DownloadPrefix, agentrules.DownloadRetentionDays); err != nil {
				return err
			}
			logger.InfoContext(ctx, "已设置下载文件的过期规则", "days", agentrules.DownloadRetentionDays)
		}
	}
	logger.InfoContext(ctx, "迁移完成")
	return nil
}
