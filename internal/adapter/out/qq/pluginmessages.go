package qq

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/markdown"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 插件的消息留出 10 分钟的余量，比 answerWindow 多留的理由没有记下来。
	passiveWindow = qqmessage.ReplyWindow - 10*time.Minute
	// 行数超过上限时平台可能拒收整个键盘。
	// 官方文档写的是最多 5 行、每行最多 5 个按钮，没有实测过。
	keyboardRows = 5
)

// 每个按钮占一行，契约许诺的比键盘放得下的多时，这里编译不过。
const _ = uint(keyboardRows - plugin.ButtonLimit)

type PluginMessages struct {
	pictures *qqmessage.Pictures
}

func NewPluginMessages(pictures *qqmessage.Pictures) *PluginMessages {
	return &PluginMessages{pictures: pictures}
}

func (m *PluginMessages) Send(ctx context.Context, pluginID string, out plugin.Outgoing) error {
	msg, plain, err := m.message(pluginID, out)
	if err != nil {
		return err
	}
	done := false
	if out.HTML != "" {
		draw := func() ([]byte, error) { return m.pictures.HTML(ctx, out.HTML) }
		send := func(image *message.Message) error { return m.deliver(ctx, out, image, nil) }
		done, err = m.pictures.DrawAndSend(ctx, out.Workspace, draw, send, "插件的消息发不成图片，改发文字")
	}
	if !done {
		err = m.deliver(ctx, out, msg, plain)
	}
	err = mapUndelivered(err)
	if errors.Is(err, plugin.ErrNotDelivered) {
		m.pictures.Warn(ctx, out.Workspace, "平台没有收下插件的消息", err)
	}
	return err
}

func (m *PluginMessages) deliver(ctx context.Context, out plugin.Outgoing, msg, plain *message.Message) error {
	if out.ReplyTo != "" && time.Since(out.ReplyAt) < passiveWindow {
		err := m.sendWithPlainFallback(ctx, out.Workspace, msg, plain, out.ReplyTo)
		if !qqmessage.Refused(err) {
			return err
		}
	}
	return m.sendWithPlainFallback(ctx, out.Workspace, msg, plain, "")
}

// 带按钮的消息被拒收时去掉按钮再发一次，因为按钮能做的事都有命令可做。
func (m *PluginMessages) sendWithPlainFallback(ctx context.Context, workspace plugin.Workspace, msg, plain *message.Message, replyTo string) error {
	err := m.sendOnce(ctx, workspace, msg, replyTo)
	if qqmessage.Refused(err) && plain != nil {
		err = m.sendOnce(ctx, workspace, plain, replyTo)
	}
	return err
}

func (m *PluginMessages) sendOnce(ctx context.Context, workspace plugin.Workspace, msg *message.Message, replyTo string) error {
	if replyTo == "" {
		return sendProactive(ctx, m.pictures.Bot, workspace, msg)
	}
	return sendReply(ctx, m.pictures.Bot, workspace, replyTo, 0, msg)
}

// plain 是去掉按钮的同一条消息，没有按钮时是 nil。
// 按钮和 @ 只在 Markdown 消息里有效，图片消息里放不了。
func (m *PluginMessages) message(pluginID string, out plugin.Outgoing) (msg, plain *message.Message, err error) {
	if out.HTML != "" && (len(out.Mentions) > 0 || len(out.Buttons) > 0) {
		return nil, nil, fmt.Errorf("插件 %s 的消息有 HTML，不能再带 @ 或按钮", pluginID)
	}
	if len(out.Buttons) > plugin.ButtonLimit {
		return nil, nil, fmt.Errorf("插件 %s 的消息有 %d 个按钮，最多 %d 个", pluginID, len(out.Buttons), plugin.ButtonLimit)
	}
	var rows []message.Row
	for i, b := range out.Buttons {
		button, err := pluginButton(out.Workspace.Kind, pluginID, b, i)
		if err != nil {
			return nil, nil, err
		}
		rows = append(rows, message.Row{Buttons: []message.Button{button}})
	}
	plain = qqmessage.TextMessage(out.Workspace.Kind, out.Mentions, out.Text, false)
	if len(rows) == 0 {
		return plain, nil, nil
	}
	return qqmessage.TextMessage(out.Workspace.Kind, out.Mentions, markdown.Literal(out.Text), true).WithKeyboard(&message.Keyboard{Rows: rows}), plain, nil
}

var _ port.PluginMessages = (*PluginMessages)(nil)
