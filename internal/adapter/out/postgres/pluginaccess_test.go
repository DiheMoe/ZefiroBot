package postgres

import (
	"context"
	"testing"
	"time"

	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestAccessStateKeepsWorkspacesAndPluginsApart(t *testing.T) {
	ctx := context.Background()
	pool := newPlatformDatabase(t)
	store := NewPluginAccess(pool)
	a := plugin.Workspace{Kind: plugin.Group, ID: "a"}
	b := plugin.Workspace{Kind: plugin.Group, ID: "b"}
	now := time.Now()
	if err := store.SetWorkspacePlugin(ctx, a, "echo", true, "root", now); err != nil {
		t.Fatal(err)
	}
	if err := store.SetWorkspacePlugin(ctx, a, "echo", false, "admin", now); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPluginDisabled(ctx, "other", true, "root", now); err != nil {
		t.Fatal(err)
	}

	check := func(workspace plugin.Workspace, pluginID string, want accessrules.State) {
		t.Helper()
		got, err := store.AccessState(ctx, workspace, pluginID)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("AccessState(%s, %s) = %+v, want %+v", workspace.ID, pluginID, got, want)
		}
	}
	check(a, "echo", accessrules.State{Setting: accessrules.Off})
	check(b, "echo", accessrules.State{})
	check(a, "other", accessrules.State{GloballyDisabled: true})

	if err := store.SetPluginDisabled(ctx, "other", false, "root", now); err != nil {
		t.Fatal(err)
	}
	check(a, "other", accessrules.State{})
}
