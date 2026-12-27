package qqmessage

import "github.com/DiheMoe/ZefiroBot/internal/plugin"

const (
	ConfirmButtonPrefix = "task:confirm:"
	CancelButtonPrefix  = "task:cancel:"
)

// 要和任务按钮的 task: 分得开，因为点击时按这个前缀认出插件的按钮。
const pluginButtonPrefix = "plugin:"

// QQ 对按钮文字和按钮数据的长度上限都没有查到文档，也没有实测过。
// 按钮文字最多 10 个字来自 ZerinoBot 的注释，那里没有写出处。
// 按钮数据前面还要加上插件的标识，所以 plugin.ButtonDataLimit 留得很短。
const (
	buttonLabelLimit = 10
	_                = uint(buttonLabelLimit - plugin.ButtonLabelLimit)
)

func PluginButtonData(pluginID, data string) string {
	return pluginButtonPrefix + pluginID + ":" + data
}
