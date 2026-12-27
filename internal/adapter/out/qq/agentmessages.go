package qq

import (
	"context"
	"fmt"

	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type AgentMessages struct {
	pictures *qqmessage.Pictures
}

func NewAgentMessages(pictures *qqmessage.Pictures) *AgentMessages {
	return &AgentMessages{pictures: pictures}
}

func (a *AgentMessages) Send(ctx context.Context, to plugin.Workspace, m port.AgentMessage) error {
	if m.Image != nil {
		return a.sendImage(ctx, to, m.Image)
	}
	err := sendProactive(ctx, a.pictures.Bot, to, qqmessage.TextMessage(to.Kind, nil, m.Text, m.Markdown))
	// 官方文档写着主动消息能用 Markdown，没有实测过，所以被拒收时改发纯文字。
	if m.Markdown && qqmessage.Refused(err) {
		a.pictures.Warn(ctx, to, "智能对话主动发的 Markdown 消息被拒收，改发文字", err)
		err = sendProactive(ctx, a.pictures.Bot, to, qqmessage.TextMessage(to.Kind, nil, m.Text, false))
	}
	return mapUndelivered(err)
}

func (a *AgentMessages) sendImage(ctx context.Context, to plugin.Workspace, image []byte) error {
	var sendErr error
	load := func() ([]byte, error) { return image, nil }
	send := func(m *message.Message) error {
		sendErr = sendProactive(ctx, a.pictures.Bot, to, m)
		return sendErr
	}
	done, err := a.pictures.SendImage(ctx, to, load, send, "智能对话主动发的图片没有发出去")
	switch {
	case done:
		return mapUndelivered(err)
	case sendErr != nil:
		return mapUndelivered(sendErr)
	}
	return fmt.Errorf("%w：图片没有上传成功", plugin.ErrNotDelivered)
}

func mapUndelivered(err error) error {
	if e, ok := qqmessage.Undelivered(err); ok {
		return fmt.Errorf("%w：%s", plugin.ErrNotDelivered, e.Message)
	}
	return err
}

var _ port.AgentMessages = (*AgentMessages)(nil)
