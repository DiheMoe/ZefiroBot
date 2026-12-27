package qq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/flow"

	"github.com/DiheMoe/ZefiroBot/internal/app/plugincall"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	dialogIdleTimeout = 2 * time.Minute
	dialogRetries     = 3
	dialogBusyText    = "你在这里还有未结束的对话，请稍后再试"
)

var flowActions = map[plugin.Action]flow.Action{plugin.Next: flow.Next, plugin.Retry: flow.Retry, plugin.End: flow.End}

// 引擎只截获消息，否则按钮的点击会被当成一次空的回答，按钮自己的路由收不到。
func installDialogs(bot *zerino.Bot) *flow.Engine {
	flows := flow.NewEngine()
	flows.Plugin().Rules(func(c *zerino.Ctx) bool {
		_, ok := event.MessageOf(c.Event())
		return ok
	})
	if err := bot.Install(context.Background(), flows.Plugin()); err != nil {
		panic(fmt.Sprintf("安装多轮对话的引擎：%v", err))
	}
	return flows
}

type dialogState struct {
	Plugin json.RawMessage
}

// 只有命令所在的消息带着这个标记。
// 不能按步骤的序号判断是不是命令所在的消息，因为第 0 步返回 Retry 以后，下一条消息重跑的还是第 0 步。
type commandMessageKey struct{}

func (r *registrar) startDialog(dialog plugincall.Dialog) func(*zerino.Ctx, plugincall.Message) (bool, error) {
	f := flow.New[dialogState](dialog.Name(),
		flow.WithCancelOn(plugin.DialogCancelWord, "/"+plugin.DialogCancelWord), flow.WithIdleTimeout(dialogIdleTimeout), flow.WithMaxRetriesPerStep(dialogRetries))
	for i := range dialog.StepCount() {
		f.Step(func(c *zerino.Ctx, state *dialogState) (flow.Action, error) {
			text := c.Route().Args
			if c.Value(commandMessageKey{}) == nil {
				text = c.Text()
			}
			m, ok := messageOf(c, text)
			if !ok {
				return flow.End, nil
			}
			reply, action, next, err := dialog.Step(c, i, m, state.Plugin)
			if err != nil {
				return flow.End, refuse(c, err)
			}
			state.Plugin = next
			// 错到上限的这一次在这里结束对话，只回一条，因为等 flow 数到上限时步骤的回复已经发出去了。
			if action == plugin.Retry && flow.Retries(c) == dialogRetries {
				return flow.End, c.Reply("回答错太多次了，已结束本次对话~")
			}
			return flowActions[action], r.send(c, m.Workspace, reply)
		})
	}
	f.OnExit(func(c *zerino.Ctx, _ *dialogState, reason flow.ExitReason) error {
		if reason == flow.ExitCanceled {
			return c.Reply("已取消~")
		}
		// 空闲超时要等这个人的下一条消息到来时才发现，那条消息接着交给别的路由处理，所以不回复。
		return nil
	})
	start := flow.StartHandler(r.flows, f)
	return func(c *zerino.Ctx, m plugincall.Message) (bool, error) {
		if ok, err := dialog.Claims(c, m, c.Route().NoSpace); err != nil || !ok {
			return false, err
		}
		err := start(c.WithContext(context.WithValue(c, commandMessageKey{}, true)))
		// 会话里已有的那段对话可能是别的版本留下的，这个版本认不出，发“取消”也没用，只能等它过期，所以回复里不提取消。
		if errors.Is(err, flow.ErrBusy) {
			c.Logger().DebugContext(c, "会话里已经有对话，没有开始新的对话", "error", err)
			return true, c.Reply(dialogBusyText)
		}
		return true, err
	}
}
