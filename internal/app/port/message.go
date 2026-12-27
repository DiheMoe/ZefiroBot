package port

import (
	"context"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

// Image 不为空时只发图片，不看 Text 和 Markdown。
type AgentMessage struct {
	Text     string
	Markdown bool
	Image    []byte
}

type AgentMessages interface {
	// Send 发一条主动消息，不回复任何消息。
	// 平台没有收下时返回的错误满足 errors.Is(err, plugin.ErrNotDelivered)，别的错误表示不确定发出去没有。
	Send(ctx context.Context, to plugin.Workspace, m AgentMessage) error
}
