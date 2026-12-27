package pluginaccess

import (
	"errors"
	"slices"

	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var (
	ErrNotUsableInGroups  = refusal.New(refusal.Invalid, "该插件不支持在群聊中使用")
	ErrNotUsableInPrivate = refusal.New(refusal.Invalid, "该插件不支持在私聊中使用")
	ErrGroupOnly          = refusal.New(refusal.Invalid, "仅限群聊使用")
	ErrPrivateOnly        = refusal.New(refusal.Invalid, "仅限私聊使用")
	ErrGloballyDisabled   = refusal.New(refusal.Conflict, "插件已被全局关闭")
)

type Setting int

const (
	Unset Setting = iota
	On
	Off
)

type State struct {
	GloballyDisabled bool
	Setting          Setting
}

func UsableIn(d plugin.Descriptor, kind plugin.WorkspaceKind) bool {
	return slices.Contains(d.Workspaces, kind)
}

// 每次读的时候才算，所以全局关闭和工作区的启用同时发生时，结果仍然是关。
func Enabled(d plugin.Descriptor, st State) bool {
	switch {
	case st.GloballyDisabled:
		return false
	case st.Setting == On:
		return true
	case st.Setting == Off:
		return false
	}
	return d.DefaultEnabled
}

type Verdict int

const (
	Run Verdict = iota
	Ignore
	Denied
)

func Decide(d plugin.Descriptor, perm plugin.Permission, workspace plugin.Workspace, actor plugin.Actor, st State) Verdict {
	if !UsableIn(d, workspace.Kind) || !Enabled(d, st) {
		return Ignore
	}
	if !perm.Allows(workspace.Kind, actor) {
		return Denied
	}
	return Run
}

// 必须先调用 Decide 再调用 CheckCommand，因为命令没写 Workspaces 时由 Decide 按插件的 Workspaces 判断。
func CheckCommand(cmd plugin.Command, kind plugin.WorkspaceKind) error {
	switch {
	case len(cmd.Workspaces) == 0, slices.Contains(cmd.Workspaces, kind):
		return nil
	case slices.Contains(cmd.Workspaces, plugin.Group):
		return ErrGroupOnly
	}
	return ErrPrivateOnly
}

func Refused(err error) bool {
	return errors.As(err, new(*plugin.Denied)) || errors.Is(err, ErrGroupOnly) || errors.Is(err, ErrPrivateOnly)
}

func CheckSwitch(d plugin.Descriptor, workspace plugin.Workspace, actor plugin.Actor, enable bool, st State) error {
	if !UsableIn(d, workspace.Kind) {
		if workspace.Kind == plugin.Group {
			return ErrNotUsableInGroups
		}
		return ErrNotUsableInPrivate
	}
	if err := plugin.Require(d.SwitchPermission, workspace, actor); err != nil {
		return err
	}
	if enable && st.GloballyDisabled {
		return ErrGloballyDisabled
	}
	return nil
}
