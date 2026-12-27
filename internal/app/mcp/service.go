package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 列工具的请求最多 1 分钟，再留出读写存储的时间。
	RefreshTimeout = 90 * time.Second
	storeTimeout   = 5 * time.Second
)

var (
	ErrNoServer          = refusal.New(refusal.NotFound, "MCP 服务器不存在")
	ErrServerExists      = refusal.New(refusal.Conflict, "已有同名的 MCP 服务器")
	ErrNameTaken         = refusal.New(refusal.Invalid, "名称与已有的插件、命令或技能重复")
	ErrHeadersRequired   = refusal.New(refusal.Invalid, "更换地址或请求头解密失败时，需要重新填写全部请求头")
	ErrHeadersUnreadable = refusal.New(refusal.Invalid, "该服务器的请求头解密失败，请重新填写")
)

// ListError 的文字会给超级用户看，服务回显的凭证怎么换见 port.MCP。
type ListError struct {
	Err error
}

func (e *ListError) Error() string { return e.Err.Error() }

func (e *ListError) Unwrap() error { return e.Err }

func (e *ListError) Kind() refusal.Kind { return refusal.Upstream }

type Deps struct {
	Store     port.MCPStore
	Client    port.MCP
	Installed *accessrules.Installed
	Skills    port.SkillReader
	Logger    *slog.Logger
}

type Service struct {
	d Deps
	// 键是服务的 ID。
	catchingUp sync.Map
}

func New(d Deps) *Service {
	return &Service{d: d}
}

// Settings 的 Headers 为 nil 表示改的时候保留原来的请求头。
type Settings struct {
	Description   string
	URL           string
	Headers       map[string]string
	SuperUserOnly bool
	AllowHTTP     bool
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

func (su *SuperUser) Servers(ctx context.Context) ([]rules.Server, error) {
	return su.s.d.Store.MCPServers(ctx)
}

func (s *Service) server(ctx context.Context, name string) (rules.Server, error) {
	servers, err := s.d.Store.MCPServers(ctx)
	if err != nil {
		return rules.Server{}, err
	}
	i := slices.IndexFunc(servers, func(srv rules.Server) bool { return srv.Name == name })
	if i < 0 {
		return rules.Server{}, ErrNoServer
	}
	return servers[i], nil
}

func check(st Settings) error {
	for _, err := range []error{rules.CheckDescription(st.Description), rules.CheckURL(st.URL, st.AllowHTTP), rules.CheckHeaders(st.Headers)} {
		if err != nil {
			return err
		}
	}
	return nil
}

func (su *SuperUser) AddServer(ctx context.Context, name string, st Settings) (rules.Server, error) {
	if err := rules.CheckName(name); err != nil {
		return rules.Server{}, err
	}
	if err := check(st); err != nil {
		return rules.Server{}, err
	}
	if su.s.d.Installed.Taken(name) {
		return rules.Server{}, ErrNameTaken
	}
	switch _, err := su.s.d.Skills.Skill(ctx, name); {
	case err == nil:
		return rules.Server{}, ErrNameTaken
	case !errors.Is(err, port.ErrNotFound):
		return rules.Server{}, err
	}
	if st.Headers == nil {
		st.Headers = map[string]string{}
	}
	srv := serverOf(name, st)
	srv.Enabled = true
	srv, err := su.s.d.Store.AddMCPServer(ctx, srv, time.Now())
	if errors.Is(err, port.ErrConflict) {
		return rules.Server{}, ErrServerExists
	}
	if err != nil {
		return rules.Server{}, err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户添加了 MCP 服务", "actor_openid", plugin.ShortID(su.actor.ID), "server", srv)
	return srv, nil
}

// 换地址必须同时重新填写请求头，否则盗用超级用户账号的人能把存好的凭证发到自己的服务器上。
func (su *SuperUser) UpdateServer(ctx context.Context, name string, st Settings) (rules.Server, error) {
	old, err := su.s.server(ctx, name)
	if err != nil {
		return rules.Server{}, err
	}
	if err := check(st); err != nil {
		return rules.Server{}, err
	}
	if st.Headers == nil {
		if st.URL != old.URL || old.HeadersUnreadable {
			return rules.Server{}, ErrHeadersRequired
		}
		st.Headers = old.Headers
	}
	srv := serverOf(name, st)
	if err := su.s.d.Store.UpdateMCPServer(ctx, srv, time.Now()); errors.Is(err, port.ErrNotFound) {
		return rules.Server{}, ErrNoServer
	} else if err != nil {
		return rules.Server{}, err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户改了 MCP 服务", "actor_openid", plugin.ShortID(su.actor.ID), "server", srv)
	return su.s.server(ctx, name)
}

func serverOf(name string, st Settings) rules.Server {
	return rules.Server{
		Name:          name,
		Description:   st.Description,
		URL:           st.URL,
		Headers:       st.Headers,
		SuperUserOnly: st.SuperUserOnly,
		AllowHTTP:     st.AllowHTTP,
	}
}

func (su *SuperUser) SetEnabled(ctx context.Context, name string, enabled bool) error {
	if err := su.s.d.Store.SetMCPServerEnabled(ctx, name, enabled); errors.Is(err, port.ErrNotFound) {
		return ErrNoServer
	} else if err != nil {
		return err
	}
	msg := "超级用户关闭了 MCP 服务"
	if enabled {
		msg = "超级用户启用了 MCP 服务"
	}
	su.s.d.Logger.InfoContext(ctx, msg, "actor_openid", plugin.ShortID(su.actor.ID), slog.Group("server", "name", name))
	return nil
}

func (su *SuperUser) DeleteServer(ctx context.Context, name string) error {
	if err := su.s.d.Store.DeleteMCPServer(ctx, name); errors.Is(err, port.ErrNotFound) {
		return ErrNoServer
	} else if err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, "超级用户删除了 MCP 服务", "actor_openid", plugin.ShortID(su.actor.ID), slog.Group("server", "name", name))
	return nil
}

func (su *SuperUser) Tools(ctx context.Context, name string) (rules.Server, []rules.Tool, error) {
	srv, err := su.s.server(ctx, name)
	if err != nil {
		return rules.Server{}, nil, err
	}
	tools, err := su.s.d.Store.MCPTools(ctx, srv.ID)
	return srv, tools, err
}

func (su *SuperUser) Refresh(ctx context.Context, name string) (tools int, err error) {
	srv, err := su.s.server(ctx, name)
	if err != nil {
		return 0, err
	}
	return su.s.refresh(ctx, srv)
}

// refreshLogged 在 ctx 结束以后不记日志，所以到了期限还没刷新完时要返回 ctx.Err()，否则这一次不留任何记录。
func (s *Service) RefreshAll(ctx context.Context) error {
	readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	servers, err := s.d.Store.MCPServers(readCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("读取 MCP 服务：%w", err)
	}
	// 一次定时刷新有总的期限，最久没试过的服务先刷新，否则排在前面的服务一直很慢时，后面的服务每次都轮不到。
	slices.SortFunc(servers, func(a, b rules.Server) int { return lastTried(a).Compare(lastTried(b)) })
	for _, srv := range servers {
		s.refreshLogged(ctx, srv)
	}
	return ctx.Err()
}

func lastTried(srv rules.Server) time.Time {
	if srv.RefreshFailedAt.After(srv.RefreshedAt) {
		return srv.RefreshFailedAt
	}
	return srv.RefreshedAt
}

// 工具调用另起的刷新在自己的 goroutine 里，panic 不恢复会让整个 serve 退出。
// RefreshAll 也不能因为一个服务 panic 就停下，这个服务还没记下刷新时间的话，下一次还排在最前面，后面的服务一直轮不到。
func (s *Service) refreshLogged(ctx context.Context, srv rules.Server) {
	defer func() {
		if v := recover(); v != nil {
			s.d.Logger.ErrorContext(ctx, "刷新 MCP 服务的工具时发生 panic", "server", srv, "error", fmt.Sprint(v), "stack", string(debug.Stack()))
		}
	}()
	_, err := s.refresh(ctx, srv)
	if err != nil && ctx.Err() == nil {
		s.d.Logger.WarnContext(ctx, "刷新 MCP 服务的工具失败，目录保持不变", "server", srv, "error", err)
	}
}

// 调用方取消的刷新不算服务的失败，例如超级用户关了页面或者进程开始退出，RefreshTimeout 到了仍然算。
func (s *Service) refresh(parent context.Context, srv rules.Server) (tools int, err error) {
	if srv.HeadersUnreadable {
		return 0, ErrHeadersUnreadable
	}
	ctx, cancel := context.WithTimeout(parent, RefreshTimeout)
	defer cancel()
	listed, dropped, err := s.d.Client.ListTools(ctx, srv)
	if err != nil {
		if parent.Err() == nil {
			s.recordFailure(ctx, srv, err)
		}
		return 0, &ListError{Err: err}
	}
	listing := s.listing(ctx, srv, listed, dropped)
	if err := s.d.Store.RefreshMCPTools(ctx, srv.ID, listing, time.Now()); errors.Is(err, port.ErrNotFound) {
		return 0, ErrNoServer
	} else if err != nil {
		return 0, err
	}
	return len(listing.Tools), nil
}

// 拉取最常见的失败是超时，这时 ctx 已经过了期限，所以另起一个 ctx 记下失败。
func (s *Service) recordFailure(ctx context.Context, srv rules.Server, err error) {
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := s.d.Store.RecordMCPRefreshFailure(writeCtx, srv.ID, err.Error(), time.Now()); err != nil {
		s.d.Logger.WarnContext(ctx, "记下 MCP 服务刷新失败的原因失败", "server", srv, "error", err)
	}
}

// 服务的内容不能刷满日志，所以一次刷新跳过的工具合计只记一条，个数和第一个名字也存下来显示在网页上。
func (s *Service) listing(ctx context.Context, srv rules.Server, tools []rules.Definition, dropped []string) rules.Listing {
	listing := rules.Listing{Tools: make([]rules.Tool, 0, len(tools))}
	for _, t := range tools {
		text, err := t.Canonical()
		if !rules.ValidToolName(t.Name) || err != nil {
			dropped = append(dropped, t.Name)
			continue
		}
		listing.Tools = append(listing.Tools, rules.Tool{Name: t.Name, Definition: text})
	}
	if len(dropped) > 0 {
		listing.Skipped, listing.FirstSkipped = len(dropped), dropped[0]
		s.d.Logger.WarnContext(ctx, "跳过名字或者定义不合规范的 MCP 工具", "server", srv, "count", listing.Skipped, "first", listing.FirstSkipped)
	}
	return listing
}

func (s *Service) Usable(ctx context.Context) ([]rules.Server, error) {
	servers, err := s.d.Store.MCPServers(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(servers, func(srv rules.Server) bool {
		_, taken := s.d.Installed.Lookup(srv.Name)
		return !srv.Enabled || taken || srv.HeadersUnreadable
	}), nil
}

func (s *Service) Definitions(ctx context.Context, srv rules.Server) ([]rules.Definition, error) {
	tools, err := s.d.Store.MCPTools(ctx, srv.ID)
	if err != nil {
		return nil, err
	}
	definitions := make([]rules.Definition, len(tools))
	for i, t := range tools {
		if definitions[i], err = rules.ParseDefinition(t.Definition); err != nil {
			return nil, fmt.Errorf("MCP 服务 %s 的工具：%w", srv.Name, err)
		}
	}
	return definitions, nil
}

// 服务的定义变了时另起一次刷新让目录跟上服务。
// 刷新不在这次调用里等，否则慢的刷新会让这次调用超时，被说成结果未知。
// 脚本会同时调用几十次工具，所以一个服务同一时间只另起一次。
func (s *Service) Call(ctx context.Context, srv rules.Server, tool rules.Definition, args json.RawMessage) (port.MCPToolResult, error) {
	result, err := s.d.Client.CallTool(ctx, srv, tool, args)
	if errors.Is(err, port.ErrMCPDefinitionChanged) {
		if _, running := s.catchingUp.LoadOrStore(srv.ID, true); !running {
			go func() {
				defer s.catchingUp.Delete(srv.ID)
				s.refreshLogged(context.WithoutCancel(ctx), srv)
			}()
		}
	}
	return result, err
}
