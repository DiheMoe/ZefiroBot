package qq

import (
	"context"
	"fmt"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	sendTimeout  = 10 * time.Second
	storeTimeout = 5 * time.Second
)

type imageStore interface {
	Get(ctx context.Context, key string) ([]byte, error)
}

type AgentReplies struct {
	pictures *qqmessage.Pictures
	images   imageStore
}

func NewAgentReplies(pictures *qqmessage.Pictures, images imageStore) *AgentReplies {
	return &AgentReplies{pictures: pictures, images: images}
}

// Deliver 只依赖工作区和回复对象，因为要回复的输入可能是别的副本收下的。
// 没有回复对象时只有私聊工作区，所以 workspace.ID 就是用户的 openid。
// 主动消息有额度，所以只发一条。
// 没有验证过主动消息能不能用 Markdown，所以按纯文字发。
func (a *AgentReplies) Deliver(ctx context.Context, workspace plugin.Workspace, replyTo string, answer port.AgentReply, shown func()) error {
	if replyTo == "" {
		return sendPrivateText(ctx, a.pictures.Bot, workspace.ID, truncate.RunesEllipsis(answer.Text, oneMessageLimit))
	}
	return replier{replies: a, workspace: workspace, msgID: replyTo, text: answer.Text}.deliver(ctx, answer, shown)
}

func (a *AgentReplies) keyboard(ctx context.Context, workspace plugin.Workspace, card *taskrules.Task, buttons []port.PluginButton) *message.Keyboard {
	var rows []message.Row
	if card != nil {
		rows = cardKeyboard(*card).Rows
	}
	for i, b := range buttons {
		button, err := pluginButton(workspace.Kind, b.Plugin, b.Button, i)
		if err == nil && len(rows) == keyboardRows {
			err = fmt.Errorf("键盘最多 %d 行", keyboardRows)
		}
		if err != nil {
			a.pictures.Warn(ctx, workspace, "插件的按钮挂不上回答", err)
			continue
		}
		rows = append(rows, message.Row{Buttons: []message.Button{button}})
	}
	if len(rows) == 0 {
		return nil
	}
	return &message.Keyboard{Rows: rows}
}

func sendReply(ctx context.Context, bot *zerino.Bot, workspace plugin.Workspace, msgID string, seq int64, m *message.Message) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	_, err := bot.ReplyMessage(ctx, qqmessage.ChatOf(workspace), msgID, seq, m)
	return err
}

func sendProactive(ctx context.Context, bot *zerino.Bot, workspace plugin.Workspace, m *message.Message) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	_, err := bot.SendProactive(ctx, qqmessage.ChatOf(workspace), m)
	return err
}

var _ port.AgentReplies = (*AgentReplies)(nil)
