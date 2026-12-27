package postgres

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var embedded embed.FS

// FS 里的迁移文件要放在 migrations 目录下，newProvider 只读这个目录。
type MigrationSet struct {
	Schema string
	FS     fs.FS
}

var PlatformMigrations = MigrationSet{Schema: "platform", FS: embedded}

func PluginMigrations(pluginID string, files fs.FS) MigrationSet {
	if pluginID == "public" {
		panic("插件的标识不能是 public，PostgreSQL 自带这个 schema")
	}
	return MigrationSet{Schema: pluginID, FS: files}
}

const (
	// 这个数字没有含义，只要和别的咨询锁不同就行。
	migrationLockKey int64 = 74260001
	unlockTimeout          = 5 * time.Second
)

func Migrate(ctx context.Context, db *sql.DB, sets []MigrationSet, logger *slog.Logger) error {
	// 咨询锁属于会话，加锁和解锁必须用同一个连接。
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("获取数据库连接：%w", err)
	}
	defer func() { _ = conn.Close() }()
	// 不限等迁移锁的时间，两个 migrate 同时运行时后一个要等前一个做完，否则等到 lock_timeout 就失败。
	if _, err := conn.ExecContext(ctx, "SET lock_timeout = 0"); err != nil {
		return fmt.Errorf("设置等迁移锁的时间：%w", err)
	}
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", migrationLockKey); err != nil {
		return fmt.Errorf("获取迁移锁：%w", err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
		defer cancel()
		_, _ = conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", migrationLockKey)
	}()
	for _, set := range sets {
		if _, err := conn.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{set.Schema}.Sanitize()); err != nil {
			return fmt.Errorf("创建 schema %s：%w", set.Schema, err)
		}
		provider, err := newProvider(db, set)
		if err != nil {
			return err
		}
		results, err := provider.Up(ctx)
		if err != nil {
			return fmt.Errorf("执行 schema %s 的数据库迁移：%w", set.Schema, err)
		}
		for _, r := range results {
			logger.InfoContext(ctx, "已执行数据库迁移", "schema", set.Schema, "migration", r.Source.Version, "duration_ms", r.Duration.Milliseconds())
		}
	}
	return nil
}

func CheckMigrated(ctx context.Context, db *sql.DB, sets []MigrationSet) error {
	for _, set := range sets {
		// goose 在版本表不存在时会去建它，而就绪检查不能改数据库。
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", set.Schema+".goose_db_version").Scan(&exists); err != nil {
			return fmt.Errorf("检查 schema %s 的数据库迁移：%w", set.Schema, err)
		}
		if !exists {
			return fmt.Errorf("schema %s 还有没执行的数据库迁移", set.Schema)
		}
		provider, err := newProvider(db, set)
		if err != nil {
			return err
		}
		pending, err := provider.HasPending(ctx)
		if err != nil {
			return fmt.Errorf("检查 schema %s 的数据库迁移：%w", set.Schema, err)
		}
		if pending {
			return fmt.Errorf("schema %s 还有没执行的数据库迁移", set.Schema)
		}
	}
	return nil
}

func newProvider(db *sql.DB, set MigrationSet) (*goose.Provider, error) {
	dir, _ := fs.Sub(set.FS, "migrations")
	provider, err := goose.NewProvider(goose.DialectPostgres, db, dir,
		goose.WithTableName(set.Schema+".goose_db_version"),
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return nil, fmt.Errorf("加载 schema %s 的数据库迁移：%w", set.Schema, err)
	}
	return provider, nil
}
