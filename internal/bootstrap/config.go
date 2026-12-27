package bootstrap

import (
	"encoding/base64"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/objectstore"
	"github.com/DiheMoe/ZefiroBot/internal/lib/envvar"
)

type serveConfig struct {
	appID       string
	appSecret   string
	superUsers  []string
	database    *pgxpool.Config
	secretKey   [32]byte
	userAgent   string
	scriptAddr  string
	runnerToken string
	renderURL   string
	renderKey   string
	publicURL   string
	storage     *objectstore.Config
}

func loadServeConfig() (serveConfig, error) {
	env := envvar.New(os.Getenv)
	env.Require("QQ_APP_ID", "QQ_APP_SECRET", "ZEFIRO_USER_AGENT")
	// ZerinoBot 用冒号分隔 Store 里的 key，AppID 里有冒号时它会 panic。
	if strings.Contains(env.Get("QQ_APP_ID"), ":") {
		env.Fail("QQ_APP_ID 的值不能含有冒号")
	}
	cfg := serveConfig{
		appID:       env.Get("QQ_APP_ID"),
		appSecret:   env.Get("QQ_APP_SECRET"),
		superUsers:  parseSuperUsers(env),
		database:    loadDatabaseConfig(env),
		secretKey:   loadSecretKey(env),
		userAgent:   loadUserAgent(env),
		scriptAddr:  loadScriptAddr(env),
		runnerToken: loadRunnerToken(env),
		// 二维码里的链接是这个地址接上 /documents/ 和令牌，令牌就是看原文的凭证，所以只接受不带路径的 https 地址。
		publicURL: env.Origin("ZEFIRO_PUBLIC_URL"),
		storage:   loadObjectStorage(env),
	}
	cfg.renderURL, cfg.renderKey = loadRender(env)
	if err := env.Err(); err != nil {
		return serveConfig{}, err
	}
	limitServePool(cfg.database)
	return cfg, nil
}

func loadSecretKey(env *envvar.Reader) [32]byte {
	env.Require("ZEFIRO_SECRET_KEY")
	value := env.Get("ZEFIRO_SECRET_KEY")
	if value == "" {
		return [32]byte{}
	}
	key, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(key) != 32 {
		env.Fail("ZEFIRO_SECRET_KEY 必须是 32 字节随机数的 base64 编码")
		return [32]byte{}
	}
	return [32]byte(key)
}

func loadUserAgent(env *envvar.Reader) string {
	value := env.Get("ZEFIRO_USER_AGENT")
	if strings.ContainsFunc(value, unicode.IsControl) {
		env.Fail("ZEFIRO_USER_AGENT 的值不能含有控制字符")
		return ""
	}
	return value
}

// Runner 的接口对公网开放，短的令牌经不起猜。
func loadRunnerToken(env *envvar.Reader) string {
	value := env.Token("ZEFIRO_RUNNER_TOKEN")
	if value != "" && len(value) < 32 {
		env.Fail("ZEFIRO_RUNNER_TOKEN 至少要 32 个字符")
		return ""
	}
	return value
}

func loadScriptAddr(env *envvar.Reader) string {
	value := env.Get("ZEFIRO_SCRIPT_ADDR")
	if value == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(value)
	if number, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil || host == "" || number == 0 {
		env.Fail("ZEFIRO_SCRIPT_ADDR 的值 %q 不合法，格式是 主机名:端口", value)
		return ""
	}
	return value
}

func loadRender(env *envvar.Reader) (address, key string) {
	address = optionalURL(env, "ZEFIRO_RENDER_URL")
	if address == "" {
		return "", ""
	}
	if env.Get("ZEFIRO_RENDER_API_KEY") == "" {
		env.Fail("缺少 ZEFIRO_RENDER_API_KEY，设置了 ZEFIRO_RENDER_URL 时它必须设置")
		return "", ""
	}
	return address, env.Token("ZEFIRO_RENDER_API_KEY")
}

var objectStorageVars = []string{
	"OBJECT_STORAGE_ENDPOINT",
	"OBJECT_STORAGE_REGION",
	"OBJECT_STORAGE_BUCKET",
	"OBJECT_STORAGE_ACCESS_KEY_ID",
	"OBJECT_STORAGE_SECRET_ACCESS_KEY",
}

// OBJECT_STORAGE_PATH_STYLE 在 .env.example 和 values.yaml 里已经填好，不收图片时不用清空它，所以不算在 objectStorageVars 里。
func loadObjectStorage(env *envvar.Reader) *objectstore.Config {
	var missing []string
	for _, name := range objectStorageVars {
		if env.Get(name) == "" {
			missing = append(missing, name)
		}
	}
	switch {
	case len(missing) == len(objectStorageVars):
		if env.Get("OBJECT_STORAGE_PUBLIC_URL") != "" {
			env.Fail("设置了 OBJECT_STORAGE_PUBLIC_URL 时，%s 也要设置", strings.Join(missing, "、"))
		}
		return nil
	case len(missing) > 0:
		env.Fail("缺少 %s，对象存储的这一组变量要么都设置，要么都不设置", strings.Join(missing, "、"))
		return nil
	}
	value := env.Get("OBJECT_STORAGE_PATH_STYLE")
	pathStyle, err := strconv.ParseBool(value)
	if err != nil {
		env.Fail("OBJECT_STORAGE_PATH_STYLE 的值 %q 不合法，只能是 true 或 false", value)
	}
	return &objectstore.Config{
		Endpoint:        optionalURL(env, "OBJECT_STORAGE_ENDPOINT"),
		Region:          env.Get("OBJECT_STORAGE_REGION"),
		Bucket:          env.Get("OBJECT_STORAGE_BUCKET"),
		AccessKeyID:     env.Token("OBJECT_STORAGE_ACCESS_KEY_ID"),
		SecretAccessKey: env.Token("OBJECT_STORAGE_SECRET_ACCESS_KEY"),
		PathStyle:       pathStyle,
		PublicURL:       strings.TrimRight(optionalURL(env, "OBJECT_STORAGE_PUBLIC_URL"), "/"),
	}
}

func optionalURL(env *envvar.Reader, name string) string {
	value := env.Get(name)
	if value == "" {
		return ""
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		// 不带上原值，因为地址里可能写着用户名和密码。
		env.Fail("%s 不是 http 或 https 的绝对地址", name)
		return ""
	}
	return value
}

func parseSuperUsers(env *envvar.Reader) []string {
	value := env.Get("ZEFIRO_SUPER_USERS")
	if value == "" {
		return nil
	}
	var openids []string
	for raw := range strings.SplitSeq(value, ",") {
		openid := strings.TrimSpace(raw)
		if openid == "" {
			env.Fail("ZEFIRO_SUPER_USERS 中有空的 openid")
			return nil
		}
		if slices.Contains(openids, openid) {
			env.Fail("ZEFIRO_SUPER_USERS 中 %s 写了两遍", openid)
			return nil
		}
		openids = append(openids, openid)
	}
	return openids
}

func loadDatabaseHost(env *envvar.Reader) string {
	env.Require("DATABASE_HOST")
	host := env.Get("DATABASE_HOST")
	if host == "" {
		return ""
	}
	if addr, err := netip.ParseAddr(host); strings.ContainsAny(host, "/ ") || strings.Contains(host, ":") && (err != nil || !addr.Is6()) {
		// 不带上原值，因为有人会把带密码的连接串整个填进来。
		env.Fail("DATABASE_HOST 不是主机名或 IP 地址，端口写在 DATABASE_PORT 里")
		return ""
	}
	return host
}

func loadLogLevel() (slog.Level, error) {
	env := envvar.New(os.Getenv)
	level := env.LogLevel("ZEFIRO_LOG_LEVEL")
	return level, env.Err()
}

func loadDatabasePort(env *envvar.Reader) int {
	value := env.Get("DATABASE_PORT")
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		env.Fail("DATABASE_PORT 的值 %q 不合法，必须是 1–65535 的整数", value)
		return 0
	}
	return port
}
