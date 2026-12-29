package qq

import (
	"context"
	"fmt"
	"strings"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	renderrules "github.com/DiheMoe/ZefiroBot/internal/domain/render"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	moreResultText = "发送“" + command.TaskResult + " %d”查看完整内容"
	moreAnswerText = "回答过长，后续内容已省略"
	moreAskedText  = "问题过长，后续内容已省略"
	// 回复带话的那条消息留出 1 分钟发送。
	answerWindow = qqmessage.ReplyWindow - time.Minute
)

// Notifier 发的内容里可能有编码代理写的文字，所以文字一律按纯文字发，并且让平台的标签失效。
type Notifier struct {
	pictures *qqmessage.Pictures
}

func NewNotifier(pictures *qqmessage.Pictures) *Notifier {
	return &Notifier{pictures: pictures}
}

func (n *Notifier) GlobalBudgetReached(ctx context.Context, openid string, a port.GlobalBudgetAlert) error {
	text := fmt.Sprintf("今天的费用已达到全局预算的 %d%%：%s / %s", a.Percent, a.Spent, a.Budget)
	if a.Top != nil {
		text += fmt.Sprintf("，费用最高的用户为 %s（%s）", plugin.ShortID(a.Top.RequesterID), a.Top.Cost)
	}
	return sendPrivateText(ctx, n.pictures.Bot, openid, text+"。")
}

func (n *Notifier) SpendLimitReached(ctx context.Context, openid, provider string) error {
	return sendPrivateText(ctx, n.pictures.Bot, openid, fmt.Sprintf("服务商 %s 的账户已达到消费上限，提问将失败。恢复前可以用“%s”命令切换到其他服务商。", provider, command.Model))
}

func sendPrivateText(ctx context.Context, bot *zerino.Bot, openid, text string) error {
	return sendProactive(ctx, bot, plugin.PrivateWorkspace(openid), message.Text(message.EscapeTags(text)))
}

func (n *Notifier) sendImage(ctx context.Context, to plugin.Workspace, draw func() ([]byte, error)) (bool, error) {
	send := func(m *message.Message) error { return sendProactive(ctx, n.pictures.Bot, to, m) }
	return n.pictures.DrawAndSend(ctx, to, draw, send, "任务的通知发不成图片，改发文字")
}

func (n *Notifier) NotifyFinished(ctx context.Context, to plugin.Workspace, t taskrules.Task, now time.Time) error {
	draw := func() ([]byte, error) {
		doc := finishedDocument(t, now)
		doc.QRCode = n.pictures.QRCode(n.pictures.SaveOriginal(ctx, to, doc.Title, originalOf(doc)))
		return n.pictures.Fitted(ctx, doc, fmt.Sprintf(moreResultText, t.ID))
	}
	// 图片里的链接点不了，所以交付了网页或者文件的任务只发文字。
	if t.PublishedURL() == "" && len(t.Files) == 0 {
		if done, err := n.sendImage(ctx, to, draw); done {
			return err
		}
	}
	return sendProactive(ctx, n.pictures.Bot, to, message.Text(message.EscapeTags(finishedText(t, now))))
}

// 带话的那条消息已经被 Agent 那一轮的回答回复过，那一轮可能用完了 qqmessage.ReplyParts 次被动回复，所以带话的回答只发一条。
func (n *Notifier) ReplyAnswer(ctx context.Context, m taskrules.Message) error {
	if time.Since(m.CreatedAt) >= answerWindow {
		return port.ErrReplyExpired
	}
	seq, err := reserveSeqs(ctx, n.pictures.Bot, m.ReplyTo, 1)
	if err != nil {
		return err
	}
	reply := func(msg *message.Message) error {
		return sendReply(ctx, n.pictures.Bot, m.Workspace, m.ReplyTo, seq, msg)
	}
	if n.pictures.Wants(m.Answer) {
		draw := func() ([]byte, error) {
			return n.pictures.Fitted(ctx, answerDocument(answerHeading(m), m), moreAnswerText)
		}
		if done, err := n.pictures.DrawAndSend(ctx, m.Workspace, draw, reply, "带话的回答发不成图片，改发文字"); done {
			return err
		}
	}
	return reply(message.Text(message.EscapeTags(answerText(answerHeading(m), m))))
}

func (n *Notifier) SendAnswer(ctx context.Context, openid string, m taskrules.Message) error {
	heading := lateAnswerHeading(m)
	if n.pictures.Wants(m.Answer) {
		draw := func() ([]byte, error) {
			return n.pictures.Fitted(ctx, answerDocument(heading, m), moreAnswerText)
		}
		if done, err := n.sendImage(ctx, plugin.PrivateWorkspace(openid), draw); done {
			return err
		}
	}
	return sendPrivateText(ctx, n.pictures.Bot, openid, answerText(heading, m))
}

func (n *Notifier) NotifyQuestion(ctx context.Context, openid string, q taskrules.Question) error {
	if n.pictures.Wants(q.Text) {
		to := plugin.PrivateWorkspace(openid)
		draw := func() ([]byte, error) {
			doc := askedDocument(q)
			doc.QRCode = n.pictures.QRCode(n.pictures.SaveOriginal(ctx, to, doc.Title, doc.Body))
			return n.pictures.Fitted(ctx, doc, moreAskedText)
		}
		if done, err := n.sendImage(ctx, to, draw); done {
			return err
		}
	}
	return sendPrivateText(ctx, n.pictures.Bot, openid, askedText(q))
}

func answerDocument(heading string, m taskrules.Message) renderrules.Document {
	return renderrules.Document{Title: heading, Body: strings.TrimSpace(m.Answer)}
}

var _ port.TaskNotifier = (*Notifier)(nil)
var _ port.BudgetAlerts = (*Notifier)(nil)
