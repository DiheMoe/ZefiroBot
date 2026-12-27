package pluginmessage

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var reminder = plugin.Descriptor{
	ID:               "reminder",
	Name:             "提醒",
	Summary:          "提醒",
	Help:             "# 提醒",
	Workspaces:       []plugin.WorkspaceKind{plugin.Group, plugin.Private},
	DefaultEnabled:   true,
	SwitchPermission: plugin.WorkspaceAdmin,
}

type turnedOff struct {
	port.PluginAccess
	workspaces []string
}

func (s turnedOff) AccessState(_ context.Context, workspace plugin.Workspace, _ string) (accessrules.State, error) {
	if slices.Contains(s.workspaces, workspace.ID) {
		return accessrules.State{Setting: accessrules.Off}, nil
	}
	return accessrules.State{}, nil
}

type banned struct {
	port.WorkspaceMembers
	openids []string
}

func (b banned) Banned(_ context.Context, openid string) (bool, error) {
	return slices.Contains(b.openids, openid), nil
}

type recordedMessages struct {
	sent []plugin.Outgoing
}

func (r *recordedMessages) Send(_ context.Context, _ string, m plugin.Outgoing) error {
	r.sent = append(r.sent, m)
	return nil
}

func newService(off, bannedIDs []string) (*Service, *recordedMessages) {
	out := &recordedMessages{}
	return New(Deps{
		Access:  pluginaccess.New(pluginaccess.Deps{Installed: accessrules.NewInstalled([]plugin.Descriptor{reminder}, nil), Store: turnedOff{workspaces: off}}),
		Members: member.New(member.Deps{Members: banned{openids: bannedIDs}}),
		Out:     out,
	}), out
}

func TestAPluginMessageToAWorkspaceWhereThePluginIsOffIsRefusedAndNotSent(t *testing.T) {
	s, out := newService([]string{"off"}, nil)

	if err := s.Send(t.Context(), reminder.ID, plugin.Outgoing{Workspace: plugin.Workspace{Kind: plugin.Group, ID: "off"}, Text: "喝水"}); !errors.Is(err, plugin.ErrNotDelivered) {
		t.Fatalf("send where the plugin is off = %v, want ErrNotDelivered", err)
	}
	if len(out.sent) != 0 {
		t.Fatalf("sent %+v where the plugin is off, want nothing", out.sent)
	}
	if err := s.Send(t.Context(), reminder.ID, plugin.Outgoing{Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, Text: "喝水"}); err != nil || len(out.sent) != 1 {
		t.Fatalf("send where the plugin is on = %v after %d messages, want it sent", err, len(out.sent))
	}
}

func TestAPluginMessageForABannedAuthorIsRefusedAndNotSent(t *testing.T) {
	s, out := newService(nil, []string{"B"})
	m := plugin.Outgoing{Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, OnBehalfOf: "B", Text: "喝水", Mentions: []string{"A"}}

	if err := s.Send(t.Context(), reminder.ID, m); !errors.Is(err, plugin.ErrNotDelivered) {
		t.Fatalf("send for a banned author = %v, want ErrNotDelivered", err)
	}
	if len(out.sent) != 0 {
		t.Fatalf("sent %+v for a banned author, want nothing", out.sent)
	}
	m.OnBehalfOf = "A"
	if err := s.Send(t.Context(), reminder.ID, m); err != nil || len(out.sent) != 1 {
		t.Fatalf("send for an author who is not banned = %v after %d messages, want it sent", err, len(out.sent))
	}
}
