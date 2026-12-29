package agent

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	mcpapp "github.com/DiheMoe/ZefiroBot/internal/app/mcp"
	memberapp "github.com/DiheMoe/ZefiroBot/internal/app/member"
	memoryapp "github.com/DiheMoe/ZefiroBot/internal/app/memory"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

//go:embed help.md
var help string

// Agent 不是业务插件，登记进插件目录只是为了借用按工作区开关和全局关闭。
var Descriptor = plugin.Descriptor{
	ID:               "agent",
	Name:             "智能对话",
	Summary:          "用大模型回答问题，在群聊中需要 @ 机器人并以 # 开头",
	Help:             help,
	Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
	DefaultEnabled:   false,
	SwitchPermission: plugin.SuperUserOnly,
}

var (
	ErrDisabled      = refusal.New(refusal.Conflict, "智能对话未启用")
	ErrNoModel       = errors.New("尚未选择模型")
	ErrTooFrequent   = refusal.New(refusal.RateLimited, "提问过于频繁，请稍后再试")
	ErrSilenced      = errors.New("提问太频繁，已经提醒过")
	ErrQueueFull     = refusal.New(refusal.Unavailable, "排队的消息过多，请稍后再试")
	ErrBusy          = refusal.New(refusal.Unavailable, "正在回复")
	ErrNothingToStop = refusal.New(refusal.Conflict, "当前没有正在进行的回答")
	ErrToolService   = refusal.New(refusal.Invalid, "该工具不能用这个服务")
	ErrNoToolKey     = refusal.New(refusal.NotFound, "该工具没有设置 API Key")
)

// Tasks、Scripts、Pictures、ImageStore 和 PublicFiles 为 nil 表示没有配置，对应的功能不提供。
// 没有 ImageStore 时也不能画图、取头像和主动发图片，因为图片都经过它。
// ReplyWindow 是收到一条消息以后还能回复它的时间，一轮回答要在这之前发出去。
// Stopping 在 serve 开始退出时关闭，见 Run。
type Deps struct {
	LLM               *llm.Service
	Memory            *memoryapp.Service
	Settings          port.AgentSettings
	Conversation      port.Conversation
	ConversationPages port.ConversationPages
	ChatRecords       port.ChatRecords
	ImageStore        port.ImageStore
	ImageFitter       port.ImageFitter
	PublicFiles       port.PublicFiles
	Pictures          port.AgentPictures
	Messages          port.AgentMessages
	Members           *memberapp.Service
	Bot               port.BotProfile
	Attachments       port.Attachments
	Leases            port.Leases
	Asks              port.AskCounter
	Access            *pluginaccess.Service
	Plugins           []plugin.Plugin
	MCP               *mcpapp.Service
	Skills            port.SkillReader
	ToolKeys          port.ToolKeys
	Search            map[string]port.WebSearch
	Pages             port.PageFetcher
	PageFallback      map[string]port.FallbackPageReader
	Downloads         port.FileDownloader
	WebsiteHosts      map[string]port.WebsiteHost
	CodeHosts         map[string]port.CodeHost
	Websites          port.Websites
	Tasks             *task.Service
	Scripts           port.ScriptRunner
	Replies           port.AgentReplies
	SuperUsers        []string
	ReplyFormat       string
	ReplyWindow       time.Duration
	Stopping          <-chan struct{}
	Logger            *slog.Logger
}

type Service struct {
	d      Deps
	prompt string
	pages  pageCache
	wake   chan plugin.Workspace
	idle   chan idleConversation
	// 从链接下载的文件整个放在内存里，几个人同时下载会占满内存，所以一个进程一次只下载一个。
	transfers chan struct{}
}

func New(d Deps) *Service {
	s := &Service{d: d, prompt: platformPrompt(d.ReplyFormat, d.Tasks != nil), wake: make(chan plugin.Workspace, 64), idle: make(chan idleConversation, 64), transfers: make(chan struct{}, 1)}
	tools := s.builtinTools(nil)
	for _, t := range tools {
		if !rules.Reserved(t.Name) {
			panic(fmt.Sprintf("内置工具 %q 没有登记在 rules 的 builtinTools 里", t.Name))
		}
	}
	for _, p := range d.Plugins {
		for _, t := range p.Tools {
			if rules.Reserved(t.Name) {
				panic(fmt.Sprintf("插件 %s 的工具名 %q 是内置工具的名字", p.Descriptor.ID, t.Name))
			}
		}
		tools = append(tools, p.Tools...)
	}
	if err := rules.CheckTools(tools); err != nil {
		panic(err.Error())
	}
	return s
}

func (s *Service) isSuperUser(id string) bool {
	return slices.Contains(s.d.SuperUsers, id)
}

func (s *Service) warn(ctx context.Context, workspace plugin.Workspace, msg string, err error) {
	s.d.Logger.WarnContext(ctx, msg, "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "error", err)
}

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}
