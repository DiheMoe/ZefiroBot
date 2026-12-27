package qq

import (
	"testing"

	"github.com/DiheMoe/ZerinoBot/message"

	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func TestButtonsInAPrivateChatAreNotLimitedToOneUserSoThatQQDoesNotBlockTheClick(t *testing.T) {
	card := cardKeyboard(taskrules.Task{ID: 7, Workspace: plugin.PrivateWorkspace("u"), RequesterID: "u"})
	fromPlugin, err := pluginButton(plugin.Private, "reminder", plugin.Button{Label: "取消提醒 3", Data: "3", Users: []string{"u"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range append(card.Rows[0].Buttons, fromPlugin) {
		if p := b.Action.Permission; p.Type != message.PermissionEveryone || len(p.UserIDs) != 0 {
			t.Errorf("button %q has permission %+v, want everyone", b.RenderData.Label, p)
		}
	}
}
