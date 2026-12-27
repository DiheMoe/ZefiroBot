package pgtest

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

var (
	baseDSN    string
	databaseID atomic.Int64
)

// noDocker 是环境变量 ZEFIRO_NO_DOCKER 的值，由测试读出来传进来，因为 lib 不读环境变量。
func Run(m *testing.M, noDocker string) int {
	if noDocker != "" {
		fmt.Println("跳过这个包的测试：设置了 ZEFIRO_NO_DOCKER，沙箱里不能启动容器")
		return 0
	}
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine",
		tcpostgres.WithUsername("zefiro"),
		tcpostgres.WithPassword("zefiro"),
		tcpostgres.WithDatabase("zefiro"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = testcontainers.TerminateContainer(container) }()
	baseDSN, err = container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

func NewUnmigratedDatabase(t *testing.T) (*pgxpool.Pool, *sql.DB) {
	t.Helper()
	ctx := context.Background()
	name := "t" + strconv.FormatInt(databaseID.Add(1), 10)
	admin, err := pgx.Connect(ctx, baseDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	// 连接池的默认大小和 CPU 个数有关，CPU 少时会比测试里并发的请求少，挡住一部分请求。
	cfg.MaxConns = 10
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	return pool, db
}

// 插件的测试不能导入平台的适配器，所以这里直接用 goose 执行迁移。
func NewDatabase(t *testing.T, schema string, migrations fs.FS) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, db := NewUnmigratedDatabase(t)
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	dir, _ := fs.Sub(migrations, "migrations")
	provider, err := goose.NewProvider(goose.DialectPostgres, db, dir,
		goose.WithTableName(schema+".goose_db_version"), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	return pool
}

func WaitForLockWaiters(t *testing.T, pool *pgxpool.Pool, enough func(waiting int) bool) {
	t.Helper()
	for {
		var waiting int
		err := pool.QueryRow(context.Background(), `
			SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE NOT l.granted AND a.datname = current_database()`).Scan(&waiting)
		if err != nil {
			t.Error(err)
			return
		}
		if enough(waiting) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}
