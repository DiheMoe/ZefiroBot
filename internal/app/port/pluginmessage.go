package port

import (
	"context"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// 用户点消息上的按钮时，按 pluginID 交回这个插件。
// 平台拒收时 Send 返回包着 plugin.ErrNotDelivered 的错误。
type PluginMessages interface {
	Send(ctx context.Context, pluginID string, m plugin.Outgoing) error
}
