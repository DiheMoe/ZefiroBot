package pluginaccess

import (
	"context"
	"log/slog"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var ErrNoPlugin = refusal.New(refusal.NotFound, "插件不存在")

type Deps struct {
	Installed *rules.Installed
	Store     port.PluginAccess
	Logger    *slog.Logger
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	return &Service{d: d}
}

type Entry struct {
	Plugin           plugin.Descriptor
	Enabled          bool
	GloballyDisabled bool
}

func (s *Service) Lookup(nameOrID string) (plugin.Descriptor, bool) {
	return s.d.Installed.Lookup(nameOrID)
}

func (s *Service) lookupKnown(nameOrID string) (plugin.Descriptor, error) {
	d, ok := s.d.Installed.Lookup(nameOrID)
	if !ok {
		return plugin.Descriptor{}, ErrNoPlugin
	}
	return d, nil
}

func (s *Service) Enabled(ctx context.Context, workspace plugin.Workspace, pluginID string) (bool, error) {
	d, err := s.lookupKnown(pluginID)
	if err != nil {
		return false, err
	}
	if !rules.UsableIn(d, workspace.Kind) {
		return false, nil
	}
	st, err := s.d.Store.AccessState(ctx, workspace, d.ID)
	if err != nil {
		return false, err
	}
	return rules.Enabled(d, st), nil
}

func (s *Service) EverSwitched(ctx context.Context, workspace plugin.Workspace, pluginID string) (bool, error) {
	st, err := s.d.Store.AccessState(ctx, workspace, pluginID)
	return st.Setting != rules.Unset, err
}

func (s *Service) Authorize(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, d plugin.Descriptor, perm plugin.Permission) (rules.Verdict, error) {
	st, err := s.d.Store.AccessState(ctx, workspace, d.ID)
	if err != nil {
		return rules.Ignore, err
	}
	return rules.Decide(d, perm, workspace, actor, st), nil
}

// AuthorizeCommand 返回 false 和 nil 时插件 d 关着或者不能用在这种工作区里，入口不出声。
// 使用权限不够时返回 *plugin.Denied，命令不能用在这种工作区里时返回 rules.ErrGroupOnly 或 rules.ErrPrivateOnly。
func (s *Service) AuthorizeCommand(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, d plugin.Descriptor, cmd plugin.Command) (bool, error) {
	verdict, err := s.Authorize(ctx, workspace, actor, d, cmd.Permission)
	switch {
	case err != nil, verdict == rules.Ignore:
		return false, err
	case verdict == rules.Denied:
		return false, &plugin.Denied{Need: cmd.Permission}
	}
	if err := rules.CheckCommand(cmd, workspace.Kind); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) List(ctx context.Context, workspace plugin.Workspace) ([]Entry, error) {
	settings, err := s.d.Store.WorkspaceSettings(ctx, workspace)
	if err != nil {
		return nil, err
	}
	disabled, err := s.d.Store.DisabledPlugins(ctx)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, d := range s.d.Installed.All() {
		if !rules.UsableIn(d, workspace.Kind) {
			continue
		}
		st := rules.State{GloballyDisabled: disabled[d.ID], Setting: settings[d.ID]}
		entries = append(entries, Entry{Plugin: d, Enabled: rules.Enabled(d, st), GloballyDisabled: st.GloballyDisabled})
	}
	return entries, nil
}

func (s *Service) Switch(ctx context.Context, workspace plugin.Workspace, actor plugin.Actor, nameOrID string, enable bool) (plugin.Descriptor, error) {
	d, err := s.lookupKnown(nameOrID)
	if err != nil {
		return d, err
	}
	st, err := s.d.Store.AccessState(ctx, workspace, d.ID)
	if err != nil {
		return d, err
	}
	if err := rules.CheckSwitch(d, workspace, actor, enable, st); err != nil {
		return d, err
	}
	if err := s.d.Store.SetWorkspacePlugin(ctx, workspace, d.ID, enable, actor.ID, time.Now()); err != nil {
		return d, err
	}
	msg := "有人在工作区里关闭了插件"
	if enable {
		msg = "有人在工作区里启用了插件"
	}
	s.d.Logger.InfoContext(ctx, msg, "actor_openid", plugin.ShortID(actor.ID), "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "plugin", d.ID)
	return d, nil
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

func (su *SuperUser) SetGloballyDisabled(ctx context.Context, nameOrID string, disable bool) (plugin.Descriptor, error) {
	d, err := su.s.lookupKnown(nameOrID)
	if err != nil {
		return d, err
	}
	if err := su.s.d.Store.SetPluginDisabled(ctx, d.ID, disable, su.actor.ID, time.Now()); err != nil {
		return d, err
	}
	msg := "超级用户全局启用了插件"
	if disable {
		msg = "超级用户全局关闭了插件"
	}
	su.s.d.Logger.InfoContext(ctx, msg, "actor_openid", plugin.ShortID(su.actor.ID), "plugin", d.ID)
	return d, nil
}
