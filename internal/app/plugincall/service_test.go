package plugincall

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type fixedAccess struct {
	port.PluginAccess
	state accessrules.State
	err   error
}

func (a fixedAccess) AccessState(context.Context, plugin.Workspace, string) (accessrules.State, error) {
	return a.state, a.err
}

func TestNoPartOfAPluginRunsWhereItIsOff(t *testing.T) {
	ran := 0
	run := func(context.Context, plugin.Call) (plugin.Reply, error) { ran++; return plugin.Reply{}, nil }
	step := func(context.Context, plugin.Call, *struct{}) (plugin.Reply, plugin.Action, error) {
		ran++
		return plugin.Reply{}, plugin.Next, nil
	}
	p := plugin.Plugin{
		Descriptor: plugin.Descriptor{
			ID:               "answer",
			Name:             "回答",
			Summary:          "回答",
			Help:             "# 回答",
			Workspaces:       []plugin.WorkspaceKind{plugin.Group},
			DefaultEnabled:   true,
			SwitchPermission: plugin.WorkspaceAdmin,
		},
		Commands: []plugin.Command{
			{Names: []string{"回答"}, Run: run, Kind: plugin.RecognizableArgs(func(context.Context, plugin.Call) (bool, error) { ran++; return true, nil })},
			{Names: []string{"登记"}, Dialog: plugin.NewDialog("register", 1, step)},
		},
		Match: func(context.Context, plugin.Call) (plugin.Reply, bool, error) {
			ran++
			return plugin.Reply{}, true, nil
		},
		Press: func(context.Context, plugin.Press) (plugin.Reply, error) { ran++; return plugin.Reply{}, nil },
	}
	group := plugin.Workspace{Kind: plugin.Group, ID: "g"}
	actor := plugin.Actor{ID: "root", SuperUser: true}
	m := Message{Workspace: group, Actor: actor}
	for _, tt := range []struct {
		name  string
		state accessrules.State
		calls int
	}{
		{"on", accessrules.State{}, 6},
		{"off in the workspace", accessrules.State{Setting: accessrules.Off}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ran = 0
			access := pluginaccess.New(pluginaccess.Deps{Installed: accessrules.NewInstalled([]plugin.Descriptor{p.Descriptor}, nil), Store: fixedAccess{state: tt.state}})
			handle := New(Deps{Access: access, Plugins: []plugin.Plugin{p}}).Plugins()[0]
			commands := handle.Commands()
			dialog, _ := commands[1].Dialog()

			_, spaced, err1 := commands[0].Run(t.Context(), m, false)
			_, glued, err2 := commands[0].Run(t.Context(), m, true)
			_, matched, err3 := handle.Match(t.Context(), m)
			_, pressed, err4 := handle.Press(t.Context(), plugin.Press{Workspace: group, Actor: actor})
			_, _, _, err5 := dialog.Step(t.Context(), 0, m, []byte("null"))
			claimed, err6 := dialog.Claims(t.Context(), m, false)

			for _, err := range []error{err1, err2, err3, err4, err5, err6} {
				if err != nil {
					t.Fatal(err)
				}
			}
			on := tt.calls > 0
			if ran != tt.calls || spaced != on || glued != on || matched != on || pressed != on || claimed != on {
				t.Fatalf("the plugin ran %d times, spaced %t, glued %t, matched %t, pressed %t, dialog claimed %t, want %d runs and every result %t", ran, spaced, glued, matched, pressed, claimed, tt.calls, on)
			}
		})
	}
}

func TestAGluedMessageIsLeftToTheLaterRoutesWhenThePluginsSwitchCannotBeRead(t *testing.T) {
	d := plugin.Descriptor{ID: "quote", Name: "报价", Summary: "报价", Help: "# 报价", Workspaces: []plugin.WorkspaceKind{plugin.Group}, DefaultEnabled: true, SwitchPermission: plugin.WorkspaceAdmin}
	p := plugin.Plugin{Descriptor: d, Commands: []plugin.Command{{
		Names: []string{"查价"},
		Kind:  plugin.RecognizableArgs(func(context.Context, plugin.Call) (bool, error) { return true, nil }),
		Run:   func(context.Context, plugin.Call) (plugin.Reply, error) { return plugin.Reply{}, nil },
	}}}
	broken := errors.New("连不上数据库")
	access := pluginaccess.New(pluginaccess.Deps{Installed: accessrules.NewInstalled([]plugin.Descriptor{d}, nil), Store: fixedAccess{err: broken}})
	command := New(Deps{Access: access, Plugins: []plugin.Plugin{p}, Logger: slog.New(slog.DiscardHandler)}).Plugins()[0].Commands()[0]
	m := Message{Workspace: plugin.Workspace{Kind: plugin.Group, ID: "g"}, Actor: plugin.Actor{ID: "u"}, Args: "又涨了啊"}

	if _, ran, err := command.Run(t.Context(), m, true); ran || err != nil {
		t.Errorf("glued: ran = %t, err = %v, want the message left to the later routes", ran, err)
	}
	if _, ran, err := command.Run(t.Context(), m, false); ran || !errors.Is(err, broken) {
		t.Errorf("spaced: ran = %t, err = %v, want %v", ran, err, broken)
	}
}
