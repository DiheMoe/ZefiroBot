package pluginaccess

import (
	"reflect"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var groupOnly = plugin.Descriptor{
	ID:               "echo",
	Name:             "回声",
	Summary:          "原样回复",
	Help:             "# 回声",
	Workspaces:       []plugin.WorkspaceKind{plugin.Group},
	DefaultEnabled:   true,
	SwitchPermission: plugin.WorkspaceAdmin,
}

func TestEnabledFollowsGlobalSwitchThenWorkspaceSettingThenDefault(t *testing.T) {
	off := groupOnly
	off.DefaultEnabled = false
	tests := []struct {
		name string
		d    plugin.Descriptor
		st   State
		want bool
	}{
		{"default on", groupOnly, State{}, true},
		{"default off", off, State{}, false},
		{"workspace turned a default-on plugin off", groupOnly, State{Setting: Off}, false},
		{"workspace turned a default-off plugin on", off, State{Setting: On}, true},
		{"global switch beats a workspace that turned it on", off, State{Setting: On, GloballyDisabled: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Enabled(tt.d, tt.st); got != tt.want {
				t.Fatalf("Enabled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDecideIgnoresCommandsThatMayNotRunAndDeniesMissingPermission(t *testing.T) {
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	private := plugin.Workspace{Kind: plugin.Private, ID: "u"}
	member := plugin.Actor{ID: "m", Role: plugin.RoleMember}
	admin := plugin.Actor{ID: "a", Role: plugin.RoleAdmin}
	tests := []struct {
		name      string
		perm      plugin.Permission
		workspace plugin.Workspace
		actor     plugin.Actor
		st        State
		want      Verdict
	}{
		{"enabled command for everyone runs", plugin.Everyone, group, member, State{}, Run},
		{"plugin not usable in a private chat is ignored", plugin.Everyone, private, member, State{}, Ignore},
		{"plugin turned off in the workspace is ignored", plugin.Everyone, group, member, State{Setting: Off}, Ignore},
		{"member using an admin command is denied", plugin.WorkspaceAdmin, group, member, State{}, Denied},
		{"admin using an admin command runs", plugin.WorkspaceAdmin, group, admin, State{}, Run},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Decide(groupOnly, tt.perm, tt.workspace, tt.actor, tt.st); got != tt.want {
				t.Fatalf("Decide = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckSwitchEnforcesPermissionWorkspaceKindAndGlobalSwitch(t *testing.T) {
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	private := plugin.Workspace{Kind: plugin.Private, ID: "u"}
	member := plugin.Actor{ID: "m", Role: plugin.RoleMember}
	owner := plugin.Actor{ID: "o", Role: plugin.RoleOwner}
	rootOnly := groupOnly
	rootOnly.SwitchPermission = plugin.SuperUserOnly
	tests := []struct {
		name      string
		d         plugin.Descriptor
		workspace plugin.Workspace
		actor     plugin.Actor
		enable    bool
		st        State
		want      error
	}{
		{"member may not switch", groupOnly, group, member, false, State{}, &plugin.Denied{Need: plugin.WorkspaceAdmin}},
		{"owner may not switch a plugin reserved for super users", rootOnly, group, owner, true, State{}, &plugin.Denied{Need: plugin.SuperUserOnly}},
		{"plugin not usable in a private chat cannot be switched there", groupOnly, private, member, true, State{}, ErrNotUsableInPrivate},
		{"globally disabled plugin cannot be enabled", groupOnly, group, owner, true, State{GloballyDisabled: true}, ErrGloballyDisabled},
		{"globally disabled plugin can still be turned off", groupOnly, group, owner, false, State{GloballyDisabled: true}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckSwitch(tt.d, tt.workspace, tt.actor, tt.enable, tt.st); !reflect.DeepEqual(err, tt.want) {
				t.Fatalf("CheckSwitch = %v, want %v", err, tt.want)
			}
		})
	}
}
