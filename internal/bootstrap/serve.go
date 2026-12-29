package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/in/ops"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/in/qq"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/in/runnerapi"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/in/web"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/anthropic"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/github"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/google"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/herenow"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/imagefit"
	mcpclient "github.com/DiheMoe/ZefiroBot/internal/adapter/out/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/modelsdev"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/objectstore"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/openai"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres"
	qqout "github.com/DiheMoe/ZefiroBot/internal/adapter/out/qq"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/script"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/smtpmail"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/tavily"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/webpage"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/zfolio"
	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/alertmail"
	"github.com/DiheMoe/ZefiroBot/internal/app/displayname"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	mcpapp "github.com/DiheMoe/ZefiroBot/internal/app/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/plugincall"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginkey"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/render"
	"github.com/DiheMoe/ZefiroBot/internal/app/scheduler"
	"github.com/DiheMoe/ZefiroBot/internal/app/share"
	skillapp "github.com/DiheMoe/ZefiroBot/internal/app/skill"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 留给入口发现 /readyz 失败并摘除本实例的时间。
	drainDelay = 5 * time.Second
	// drainDelay 和 httpShutdownTimeout 都算在 bot.Run 给关停的 20 秒里，剩下的时间留给正在处理的事件。
	httpShutdownTimeout = 5 * time.Second
	// 运维端口在机器人关停之后才关，20 秒加上停止钩子的 5 秒再加上 opsShutdownTimeout 是 27 秒，不能超过容器 30 秒的退出宽限期。
	// 框架在 20 秒到期时取消正在处理的事件，等事件返回后再取消插件的 Background，两处等待都不限时，所以取消以后还要做很久的工作会让退出超过宽限期。
	// Agent 的一轮和给超级用户的预算提醒可能超过宽限期，被杀掉只是 Agent 的租约晚 30 秒过期，或者少发这条提醒。
	// 后台工作和这 27 秒同时走，其中任务的通知在 HTTP 关掉以后才取消，之后还要占 app/task 的 exitSendTimeout，加起来也不能超过宽限期。
	opsShutdownTimeout = 2 * time.Second
)

const (
	modelsDevURL = "https://models.dev/api.json"
	tavilyURL    = "https://api.tavily.com"
	hereNowURL   = "https://here.now"
	gitHubURL    = "https://api.github.com"
)

// 按只有 2 GB 内存的服务器定的，每个副本算密码哈希最多占 76 MiB。
const hashSlots = 4

func runServe(base *slog.Logger) error {
	cfg, err := loadServeConfig()
	if err != nil {
		return err
	}
	stats := newMetrics()
	base = slog.New(countingHandler{Handler: base.Handler(), records: stats.logRecords})
	logger := base.With("component", "serve")

	signals, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stopSignals()
	// 第一个信号到达后恢复信号的默认处理，这样第二个信号会立刻结束进程。
	context.AfterFunc(signals, stopSignals)
	run, cancelRun := context.WithCancelCause(signals)
	defer cancelRun(nil)

	pool, err := pgxpool.NewWithConfig(context.Background(), cfg.database)
	if err != nil {
		return fmt.Errorf("创建 PostgreSQL 连接池：%w", err)
	}
	defer pool.Close()
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	bot := zerino.New(cfg.appID, cfg.appSecret,
		zerino.WithStore(postgres.NewBotStore(pool)),
		zerino.WithLogger(base.With("component", "bot")),
		zerino.WithCommandPrefixes(qq.CommandPrefixes()...),
		zerino.WithOnError(qq.OnError()),
		zerino.WithHTTPClient(stats.qqClient()),
	)
	var renderer port.Renderer
	if cfg.renderURL != "" {
		renderer = measuredRenderer{zfolio.New(cfg.renderURL, cfg.renderKey, cfg.userAgent), stats.service("render")}
	}
	themes := postgres.NewThemes(pool)
	shareSvc := share.New(share.Deps{Store: postgres.NewSharedDocuments(pool)})
	pictures := &qqmessage.Pictures{Bot: bot, Renderer: renderer, Themes: themes, Originals: shareSvc, PublicURL: cfg.publicURL}
	names := postgres.NewNames(pool)
	secretBox := encryption.New(cfg.secretKey)
	pluginKeys := postgres.NewPluginKeys(pool, secretBox)
	// 插件不能在 New 里发消息，因为那时 messages 还没有建好，它要的 access 依赖 loadPlugins 返回的 installed。
	var messages *pluginmessage.Service
	installed, plugins, migrations := loadPlugins(pluginDeps{
		pool: pool,
		messenger: func(pluginID string) plugin.Messenger {
			return messengerFunc(func(ctx context.Context, m plugin.Outgoing) error {
				return messages.Send(ctx, pluginID, m)
			})
		},
		nicknames: names,
		keys:      pluginKeys,
		logger:    base.With("component", "plugin"),
	})
	mcpStore := postgres.NewMCPServers(pool, secretBox)
	skillStore := postgres.NewSkills(pool)
	accessStore := postgres.NewPluginAccess(pool)
	access := pluginaccess.New(pluginaccess.Deps{Installed: installed, Store: accessStore, Logger: base.With("component", "pluginaccess")})
	notifier := qqout.NewNotifier(pictures)
	taskStore := postgres.NewTasks(pool)
	conversation := postgres.NewConversation(pool)
	agentSettings := postgres.NewAgentSettings(pool)
	noticeClaims := postgres.NewNoticeClaims(pool)
	directory := qqout.NewDirectory(bot.API())
	resolver := displayname.NewResolver(names, directory, base.With("component", "displayname"))
	var images port.ImageStore
	var publicFiles port.PublicFiles
	var imageGenerators map[agentrules.Protocol]port.ImageGenerator
	if cfg.storage != nil {
		store := objectstore.New(*cfg.storage)
		images = store
		if cfg.storage.PublicURL != "" {
			publicFiles = store
		}
		//nolint:exhaustive // Anthropic 没有画图的接口。
		imageGenerators = map[agentrules.Protocol]port.ImageGenerator{
			agentrules.Google: measuredImages{google.NewImages(cfg.userAgent, product()), stats.service("image")},
			agentrules.OpenAI: measuredImages{openai.NewImages(cfg.userAgent), stats.service("image")},
		}
	}
	attachments := qqout.NewAttachments()
	// 读网页不用 cfg.userAgent，User-Agent 要写成浏览器的样子，因为裸的程序名会被不少网站直接拒绝。
	pages := webpage.New("Mozilla/5.0 (compatible; " + product() + ")")
	tavilySearch := measuredSearch{tavily.New(tavilyURL, cfg.userAgent), stats.service("search")}
	toolKeys := postgres.NewToolKeys(pool, secretBox)
	websiteHosts := map[string]port.WebsiteHost{
		agentrules.HereNowService: measuredWebsites{herenow.New(hereNowURL, cfg.userAgent), stats.service("website")},
	}
	codeHosts := map[string]port.CodeHost{
		agentrules.GitHubService: measuredCodeHost{github.New(gitHubURL, cfg.userAgent), stats.service("code")},
	}
	taskSvc := task.New(task.Deps{
		Tasks:        taskStore,
		RunnerTasks:  taskStore,
		Notifier:     notifier,
		Sources:      images,
		PublicFiles:  publicFiles,
		ToolKeys:     toolKeys,
		WebsiteHosts: websiteHosts,
		CodeHosts:    codeHosts,
		SuperUsers:   cfg.superUsers,
		Logger:       base.With("component", "task"),
	})
	var agentTasks *task.Service
	if cfg.runnerToken != "" {
		agentTasks = taskSvc
	}
	var scripts port.ScriptRunner
	if cfg.scriptAddr != "" {
		scripts = measuredScripts{script.New(cfg.scriptAddr), stats.service("script")}
	}
	mcpSvc := mcpapp.New(mcpapp.Deps{
		Store:     mcpStore,
		Client:    mcpclient.New(cfg.userAgent, version, base.With("component", "mcpclient")),
		Installed: installed,
		Skills:    skillStore,
		Logger:    base.With("component", "mcp"),
	})
	skillSvc := skillapp.New(skillapp.Deps{Store: skillStore, Installed: installed, MCPServers: mcpStore, Logger: base.With("component", "skill")})
	llmSvc := llm.New(llm.Deps{
		Providers:     postgres.NewProviders(pool, secretBox),
		Prices:        postgres.NewPrices(pool),
		Catalog:       postgres.NewModelCatalog(pool),
		CatalogSource: modelsdev.New(modelsDevURL, cfg.userAgent, base.With("component", "modelsdev")),
		Settings:      agentSettings,
		Usage:         postgres.NewUsageLog(pool),
		Names:         names,
		Resolver:      resolver,
		NoticeClaims:  noticeClaims,
		BudgetAlerts:  notifier,
		LLMs: map[agentrules.Protocol]port.LLM{
			agentrules.Anthropic: measuredLLM{anthropic.New(cfg.userAgent), stats},
			agentrules.OpenAI:    measuredLLM{openai.New(cfg.userAgent), stats},
			// 第二个参数不能用 cfg.userAgent，因为 x-goog-api-client 的格式是 name/version，配置的 User-Agent 未必符合。
			agentrules.Google: measuredLLM{google.New(cfg.userAgent, product()), stats},
		},
		ImageGenerators: imageGenerators,
		SuperUsers:      cfg.superUsers,
		Logger:          base.With("component", "llm"),
	})
	memorySvc := memory.New(memory.Deps{
		Memories:     postgres.NewMemories(pool),
		Digests:      postgres.NewMemoryDigests(pool),
		Conversation: conversation,
		Settings:     agentSettings,
		LLM:          llmSvc,
		Logger:       base.With("component", "memory"),
	})
	background, stopBackground := context.WithCancel(context.Background())
	members := member.New(member.Deps{
		Members:          postgres.NewWorkspaceMembers(pool),
		Names:            names,
		Resolver:         resolver,
		SuperUsers:       cfg.superUsers,
		AvatarHostSuffix: qqmessage.AvatarHostSuffix,
		Logger:           base.With("component", "member"),
	})
	var agentPictures port.AgentPictures
	if pictures.Enabled() {
		agentPictures = pictures
	}
	agentSvc := agent.New(agent.Deps{
		LLM:               llmSvc,
		Memory:            memorySvc,
		Settings:          agentSettings,
		Conversation:      conversation,
		ConversationPages: postgres.NewConversationPages(pool),
		ChatRecords:       conversation,
		ImageStore:        images,
		ImageFitter:       imagefit.New(),
		PublicFiles:       publicFiles,
		Pictures:          agentPictures,
		Messages:          qqout.NewAgentMessages(pictures),
		Members:           members,
		Bot:               directory,
		Attachments:       attachments,
		Leases:            conversation,
		Asks:              postgres.NewAskCounter(pool),
		Access:            access,
		Plugins:           plugins,
		MCP:               mcpSvc,
		Skills:            skillStore,
		ToolKeys:          toolKeys,
		Search:            map[string]port.WebSearch{agentrules.TavilyService: tavilySearch},
		Pages:             pages,
		PageFallback:      map[string]port.FallbackPageReader{agentrules.TavilyService: tavilySearch},
		Downloads:         pages,
		WebsiteHosts:      websiteHosts,
		CodeHosts:         codeHosts,
		Websites:          postgres.NewWebsites(pool),
		Tasks:             agentTasks,
		Scripts:           scripts,
		Replies:           qqout.NewAgentReplies(pictures, images),
		SuperUsers:        cfg.superUsers,
		ReplyFormat:       pictures.ReplyFormat(),
		ReplyWindow:       qqmessage.ReplyWindow,
		Stopping:          background.Done(),
		Logger:            base.With("component", "agent"),
	})
	jobs := scheduler.New(scheduler.Deps{
		Claims:   postgres.NewJobClaims(pool),
		Disabled: accessStore,
		Plugins:  stats.measurePlugins(plugins),
		PlatformJobs: stats.measureJobs(accessrules.PlatformID, []plugin.Job{
			// 模型目录过期了才拉取，每小时运行一次是为了拉取失败以后一小时就重试。
			{Name: "refresh-model-catalog", Every: time.Hour, Run: llmSvc.RefreshCatalog},
			{Name: "refresh-mcp-tools", Every: 10 * time.Minute, Run: mcpSvc.RefreshAll},
			{Name: "delete-expired-rows", Every: 5 * time.Minute, Run: postgres.NewExpiredRows(pool).Delete},
		}),
		Logger: base.With("component", "scheduler"),
	})
	pluginCalls := plugincall.New(plugincall.Deps{Access: access, Attachments: attachments, Plugins: plugins, Logger: base.With("component", "plugincall")})
	messages = pluginmessage.New(pluginmessage.Deps{Access: access, Members: members, Out: qqout.NewPluginMessages(pictures)})
	webAccounts := postgres.NewWebAccounts(pool)
	accounts := account.New(account.Deps{
		Accounts:  webAccounts,
		Resets:    webAccounts,
		Attempts:  webAccounts,
		Members:   members,
		HashSlots: hashSlots,
		Logger:    base.With("component", "account"),
	})
	qq.Register(bot, qq.Deps{Version: version, Access: access, Agent: agentSvc, LLM: llmSvc, Memory: memorySvc, Tasks: taskSvc, Pictures: pictures, Accounts: accounts, Members: members, Plugins: pluginCalls, PublicURL: cfg.publicURL})

	life := &lifecycle{}
	stats.watch(life.ready, pool)
	var running sync.WaitGroup
	running.Go(func() {
		watchReadiness(background, func(ctx context.Context) error {
			if err := pool.Ping(ctx); err != nil {
				return fmt.Errorf("连接 PostgreSQL：%w", err)
			}
			return postgres.CheckMigrated(ctx, db, migrations)
		}, &life.dependenciesReady, &life.stopping, logger)
	})
	// Runner 的接口关掉以后才停，否则退出途中 Runner 交来的结果和问题存下了，却没有人发通知。
	tasks, stopTasks := context.WithCancel(context.Background())
	running.Go(func() { taskSvc.Run(tasks) })
	running.Go(func() { memorySvc.Run(background) })
	running.Go(func() { jobs.Run(background) })
	defer func() {
		stopBackground()
		stopTasks()
		running.Wait()
	}()

	publicListener, err := net.Listen("tcp", publicAddr)
	if err != nil {
		return fmt.Errorf("监听公开端口 %s：%w", publicAddr, err)
	}
	defer func() { _ = publicListener.Close() }()
	opsListener, err := net.Listen("tcp", opsAddr)
	if err != nil {
		return fmt.Errorf("监听运维端口 %s：%w", opsAddr, err)
	}
	defer func() { _ = opsListener.Close() }()

	httpLogger := base.With("component", "http")
	public := http.NewServeMux()
	public.Handle("POST "+qq.CallbackPath, stats.measureHandler("webhook", qq.NewCallbackHandler(bot, base.With("component", "webhook"))))
	// runnerapi 不检查配置的令牌是不是空的，所以没有配置令牌时不能挂这组接口。
	if cfg.runnerToken != "" {
		public.Handle(runnerapi.PathPrefix, stats.measureHandler("runner", runnerapi.NewHandler(taskSvc, cfg.runnerToken, base.With("component", "runnerapi"))))
	}
	public.Handle(web.PathPrefix, stats.measureHandler("web", web.NewHandler(web.Deps{
		Share:      shareSvc,
		Alerts:     alertmail.New(alertmail.Deps{Mailboxes: postgres.NewAlertMailboxes(pool, secretBox), Mailer: smtpmail.Mailer{}, Logger: base.With("component", "alertmail")}),
		Accounts:   accounts,
		Members:    members,
		Access:     access,
		PluginKeys: pluginkey.New(pluginkey.Deps{Store: pluginKeys, Plugins: plugins, Logger: base.With("component", "pluginkey")}),
		Agent:      agentSvc,
		LLM:        llmSvc,
		Memory:     memorySvc,
		Render:     render.New(render.Deps{Renderer: renderer, Themes: themes}),
		Tasks:      taskSvc,
		MCP:        mcpSvc,
		Skills:     skillSvc,
		Logger:     base.With("component", "web"),
	})))
	publicServer := newHTTPServer(recoverPanics(public, httpLogger), httpLogger)
	opsLogger := base.With("component", "ops")
	opsServer := newHTTPServer(recoverPanics(ops.NewHandler(life.ready, version, commit, stats.registry), opsLogger), opsLogger)
	go func() {
		cancelRun(fmt.Errorf("运维端口异常退出：%w", opsServer.Serve(opsListener)))
	}()

	servePublic := func(ctx context.Context) error {
		life.started.Store(true)
		logger.InfoContext(ctx, "服务已启动",
			"listen", publicListener.Addr().String(),
			"ops_listen", opsListener.Addr().String(),
			"super_users", len(cfg.superUsers),
			"scripts", cfg.scriptAddr != "",
			"runner_api", cfg.runnerToken != "",
			"render", cfg.renderURL != "",
			"qr_code", cfg.publicURL != "",
			"images", cfg.storage != nil,
			"downloads", publicFiles != nil,
		)
		stopped := make(chan error, 1)
		go func() { stopped <- publicServer.Serve(publicListener) }()
		var serveErr error
		select {
		case serveErr = <-stopped:
		case <-ctx.Done():
		}
		life.stopping.Store(true)
		stopBackground()
		if serveErr == nil {
			logger.InfoContext(ctx, "开始退出，等待入口摘除本实例", "drain_ms", drainDelay.Milliseconds())
			time.Sleep(drainDelay)
		}
		// 到期时还没处理完的回调由 Close 断开，平台收不到 ack 会重推。
		shutdownErr := shutdownHTTP(context.WithoutCancel(ctx), publicServer, httpShutdownTimeout)
		stopTasks()
		if serveErr == nil {
			serveErr = <-stopped
		}
		logger.InfoContext(ctx, "HTTP 服务已关闭")
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		} else {
			serveErr = fmt.Errorf("HTTP 服务异常退出：%w", serveErr)
		}
		return errors.Join(serveErr, shutdownErr)
	}

	err = bot.Run(run, servePublic)
	life.stopping.Store(true)
	if !life.started.Load() && signals.Err() != nil && errors.Is(err, context.Canceled) {
		err = nil
	}
	if cause := context.Cause(run); cause != nil && !errors.Is(cause, context.Canceled) {
		err = errors.Join(err, cause)
	}
	if opsErr := shutdownHTTP(context.Background(), opsServer, opsShutdownTimeout); opsErr != nil {
		err = errors.Join(err, fmt.Errorf("关闭运维端口：%w", opsErr))
	}
	if err == nil {
		logger.Info("服务已退出")
	}
	return err
}

func shutdownHTTP(ctx context.Context, srv *http.Server, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := srv.Shutdown(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		return srv.Close()
	}
	return err
}

type messengerFunc func(ctx context.Context, m plugin.Outgoing) error

func (f messengerFunc) Send(ctx context.Context, m plugin.Outgoing) error { return f(ctx, m) }
