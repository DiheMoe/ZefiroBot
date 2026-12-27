package bootstrap

import (
	"net"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/lib/envvar"
)

var sslModes = []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}

func loadDatabaseConfig(env *envvar.Reader) *pgxpool.Config {
	host := loadDatabaseHost(env)
	port := loadDatabasePort(env)
	env.Require("DATABASE_USERNAME", "DATABASE_PASSWORD", "DATABASE_NAME")
	user, password, name := env.Get("DATABASE_USERNAME"), env.Get("DATABASE_PASSWORD"), env.Get("DATABASE_NAME")
	sslmode := env.OneOf("DATABASE_SSLMODE", sslModes...)
	if host == "" || port == 0 || user == "" || password == "" || name == "" || sslmode == "" {
		return nil
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, strconv.Itoa(port)),
		Path:     "/" + name,
		RawQuery: url.Values{"sslmode": {sslmode}}.Encode(),
	}
	cfg, err := pgxpool.ParseConfig(u.String())
	// 不带上 pgx 的错误，因为它可能含有连接串，连接串里有密码。
	if err != nil {
		env.Fail("DATABASE_* 拼出的连接参数不合法")
		return nil
	}
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	return cfg
}

// 事务的回调里不能做外部调用，因为外部调用让事务空闲超过 60 秒时，PostgreSQL 会断开这个连接。
// migrate 不能用 statement_timeout，因为建索引可能要更久。
// 滚动更新时副本数临时翻倍，所以副本数的两倍乘上 MaxConns 要小于 PostgreSQL 的 max_connections，默认是 100。
func limitServePool(cfg *pgxpool.Config) {
	cfg.MaxConns = 20
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "30s"
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "10s"
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "60s"
}

// 5 秒还等不到表锁就要让迁移失败，过一会儿再运行。
// 滚动更新时旧版本的 serve 还在运行，迁移排队等一张表的锁时，旧版本对这张表的查询都排在迁移后面。
func limitMigratePool(cfg *pgxpool.Config) {
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "5s"
}
