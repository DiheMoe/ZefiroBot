package qq

import (
	"context"
	"sync"
	"time"

	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 文档说一次“正在输入”最长 60 秒，所以赶在它结束之前每 50 秒续一次。
	typingFor   = 60 * time.Second
	typingEvery = 50 * time.Second
	// “正在输入”占不占这条消息的被动回复次数还没有实测，在那之前一条消息最多发 3 次，给回答留出次数。
	typingLimit = 3
)

// 只在私聊里发，因为 QQ 的文档只给单聊定义了“正在输入”，ZerinoBot 的注释写了群聊返回 40034033。
func (a *AgentReplies) ShowTyping(ctx context.Context, workspace plugin.Workspace, replyTo string) func() {
	if workspace.Kind != plugin.Private || replyTo == "" {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	var typing sync.WaitGroup
	typing.Go(func() { replier{replies: a, workspace: workspace, msgID: replyTo}.keepTyping(ctx) })
	return func() {
		cancel()
		typing.Wait()
	}
}

func (r replier) keepTyping(ctx context.Context) {
	ticker := time.NewTicker(typingEvery)
	defer ticker.Stop()
	for r.sendTyping(ctx) {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// 发不出去时只记 Debug 日志，因为“正在输入”丢了不影响回答。
func (r replier) sendTyping(ctx context.Context) bool {
	more := false
	_, err := editRecord(ctx, r.replies.pictures.Bot, r.workspace, r.msgID, func(rec *replyRecord) bool {
		if more = rec.TypingSent < typingLimit; more {
			rec.TypingSent++
		}
		return more
	})
	if err == nil && !more {
		return false
	}
	if err == nil {
		err = sendReply(ctx, r.replies.pictures.Bot, r.workspace, r.msgID, 0, message.Typing(typingFor))
	}
	if err != nil && ctx.Err() == nil {
		r.replies.pictures.Bot.Logger().DebugContext(ctx, "发送“正在输入”失败", "workspace_kind", string(r.workspace.Kind), "workspace_id", r.workspace.ID, "error", err)
	}
	return true
}
