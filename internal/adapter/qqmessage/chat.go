package qqmessage

import (
	"github.com/DiheMoe/ZerinoBot/event"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// AvatarHostSuffix 要跟着网页 CSP 里的 img-src https://*.qlogo.cn，因为 CSP 不放行的地址存下来网页也显示不了。
const AvatarHostSuffix = ".qlogo.cn"

func ChatOf(workspace plugin.Workspace) event.Chat {
	if workspace.Kind == plugin.Group {
		return event.Chat{GroupOpenID: workspace.ID}
	}
	return event.Chat{UserOpenID: workspace.ID}
}
