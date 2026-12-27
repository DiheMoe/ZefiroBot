package qq

import (
	"fmt"
	"strconv"

	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// 私聊里 QQ 会拦下只让指定的人点的按钮，本人点也提示没有权限，点击不会推给机器人。
// 私聊里只有一个人，所以不限制谁能点，处理点击的代码照样检查权限。
func onlyFor(kind plugin.WorkspaceKind, users ...string) message.Permission {
	if kind == plugin.Private {
		return message.Permission{Type: message.PermissionEveryone}
	}
	return message.Permission{Type: message.PermissionUsers, UserIDs: users}
}

// 每个按钮单独一组，这样在手机 QQ 上点过一次只有这个按钮变灰，同一条消息里的其他按钮不受影响。
// ID 从 10 起，和任务卡片的 1、2 分开。
func pluginButton(kind plugin.WorkspaceKind, pluginID string, b plugin.Button, n int) (message.Button, error) {
	if len(b.Data) > plugin.ButtonDataLimit {
		return message.Button{}, fmt.Errorf("插件 %s 的按钮数据有 %d 字节，超过了 %d 字节", pluginID, len(b.Data), plugin.ButtonDataLimit)
	}
	button := message.CallbackButton(b.Label, qqmessage.PluginButtonData(pluginID, b.Data))
	button.ID, button.GroupID = strconv.Itoa(10+n), "p"+strconv.Itoa(n)
	if len(b.Users) > 0 {
		button.Action.Permission = onlyFor(kind, b.Users...)
	}
	return button, nil
}

// 两个按钮在同一组里，这样点了一个，另一个就变灰。
// 设了组的按钮必须有自己的 id，否则平台拒收整个键盘，返回 40011021“请求参数rows.buttons.id无效”。
func cardKeyboard(t taskrules.Task) *message.Keyboard {
	buttons := []message.Button{
		message.CallbackButton("确认", qqmessage.ConfirmButtonPrefix+strconv.FormatInt(t.ID, 10)),
		message.CallbackButton("取消", qqmessage.CancelButtonPrefix+strconv.FormatInt(t.ID, 10)),
	}
	for i := range buttons {
		buttons[i].ID = strconv.Itoa(i + 1)
		buttons[i].Action.Permission = onlyFor(t.Workspace.Kind, t.RequesterID)
		buttons[i].GroupID = "card"
	}
	return &message.Keyboard{Rows: []message.Row{{Buttons: buttons}}}
}

func cardNote(t taskrules.Task) string {
	return fmt.Sprintf("任务 %d 等待确认，%d 分钟内有效。", t.ID, int(taskrules.ConfirmWindow.Minutes()))
}
