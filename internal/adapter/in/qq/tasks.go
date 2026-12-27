package qq

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/event"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/task"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	taskrules "github.com/DiheMoe/ZefiroBot/internal/domain/task"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type taskCommands struct {
	svc      *task.Service
	pictures *qqmessage.Pictures
}

// 确认和取消不经过模型，这样网页里的指令伪造不了确认，模型出问题时也能叫停任务。
func (r *registrar) registerTasks(svc *task.Service) {
	t := &taskCommands{svc: svc, pictures: r.pictures}
	isTaskNumber := recognizedBy(func(args string) bool {
		_, ok := taskNumber(args)
		return ok
	})
	superUserCommand(r, []string{command.ConfirmTask}, isTaskNumber, svc.SuperUser, t.confirm)
	superUserCommand(r, []string{command.CancelTask}, isTaskNumber, svc.SuperUser, t.cancel)
	superUserCommand(r, []string{command.TaskResult}, isTaskNumber, svc.SuperUser, t.result)
	zerino.On[*event.Interaction](r.bot).Handle(t.press)
}

func taskNumber(args string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(args), 10, 64)
	return id, err == nil && id > 0
}

func (t *taskCommands) confirm(c *zerino.Ctx, _ plugin.Workspace, su *task.SuperUser) error {
	id, ok := taskNumber(c.Route().Args)
	if !ok {
		return c.Reply("用法：确认任务 <任务号>，例如“确认任务 7”")
	}
	text, _, err := t.confirmTask(c, su, id)
	return replyUnlessErr(c, text, err)
}

func (t *taskCommands) cancel(c *zerino.Ctx, _ plugin.Workspace, su *task.SuperUser) error {
	id, ok := taskNumber(c.Route().Args)
	if !ok {
		return c.Reply("用法：取消任务 <任务号>，例如“取消任务 7”")
	}
	text, _, err := t.cancelTask(c, su, id)
	return replyUnlessErr(c, text, err)
}

// 按钮和命令一样，任何超级用户都能确认和取消。
// 群里只有发起任务的人点得动按钮，那是发按钮时设的权限，这里不检查。
// 先用交互的事件 ID 回复，再回应点击，实测两步都能成功，反过来的顺序没有测过。
// 回应晚 30 秒以内客户端也照常显示。
func (t *taskCommands) press(c *zerino.Ctx, e *event.Interaction) error {
	data := e.Data.Resolved.ButtonData
	act := t.confirmTask
	number, ok := strings.CutPrefix(data, qqmessage.ConfirmButtonPrefix)
	if !ok {
		act = t.cancelTask
		number, ok = strings.CutPrefix(data, qqmessage.CancelButtonPrefix)
	}
	id, valid := taskNumber(number)
	if !ok || !valid {
		return zerino.SkipRoute
	}
	_, actor, known := callerOf(c)
	if !known {
		return nil
	}
	var text string
	var code api.InteractionCode
	su, err := t.svc.SuperUser(actor)
	if err == nil {
		text, code, err = act(c, su, id)
	} else {
		text, code, err = refuseTask(id, err)
	}
	err = replyUnlessErr(c, text, err)
	if rerr := c.RespondInteraction(code); rerr != nil {
		c.Logger().WarnContext(c, "回应按钮的点击失败", "error", rerr)
	}
	return err
}

func (t *taskCommands) confirmTask(ctx context.Context, su *task.SuperUser, id int64) (string, api.InteractionCode, error) {
	current, online, err := su.Confirm(ctx, id)
	switch {
	case errors.Is(err, taskrules.ErrExpired):
		return fmt.Sprintf("任务 %d 超过 %d 分钟未确认，已过期，请重新发起", id, int(taskrules.ConfirmWindow.Minutes())), api.InteractionFailed, nil
	case errors.Is(err, taskrules.ErrNotPending):
		code := api.InteractionFailed
		if !current.ConfirmedAt.IsZero() {
			code = api.InteractionDuplicate
		}
		return fmt.Sprintf("任务 %d 的状态为“%s”，不能再确认", id, current.Status.Label()), code, nil
	case errors.Is(err, taskrules.ErrCardNotShown):
		return fmt.Sprintf("任务 %d 的确认卡片尚未发送到聊天中，暂时无法确认。如果一直没有收到卡片，请重新发起任务", id), api.InteractionFailed, nil
	case err != nil:
		return refuseTask(id, err)
	case !online:
		return fmt.Sprintf("任务 %d 已确认，Runner 离线，上线后开始执行", id), api.InteractionOK, nil
	}
	return fmt.Sprintf("任务 %d 已确认，正在排队", id), api.InteractionOK, nil
}

func (t *taskCommands) cancelTask(ctx context.Context, su *task.SuperUser, id int64) (string, api.InteractionCode, error) {
	current, err := su.Cancel(ctx, id)
	switch {
	case errors.Is(err, taskrules.ErrNotActive):
		code := api.InteractionFailed
		// 已过期的任务不会再开始，点取消的人要的结果已经有了，所以回应成功。
		switch current.Status {
		case taskrules.Expired:
			code = api.InteractionOK
		case taskrules.Canceled:
			code = api.InteractionDuplicate
		}
		return fmt.Sprintf("任务 %d 的状态为“%s”，无法取消", id, current.Status.Label()), code, nil
	case err != nil:
		return refuseTask(id, err)
	case current.Status == taskrules.Canceled:
		return fmt.Sprintf("任务 %d 已取消", id), api.InteractionOK, nil
	}
	return fmt.Sprintf("已请求取消任务 %d，编码代理停止后会发送通知", id), api.InteractionOK, nil
}

// 最终回答是编码代理写的，所以文字按纯文字发，并且让平台的标签失效。
func (t *taskCommands) result(c *zerino.Ctx, workspace plugin.Workspace, su *task.SuperUser) error {
	id, ok := taskNumber(c.Route().Args)
	if !ok {
		return c.Reply("用法：查看任务结果 <任务号>，例如“查看任务结果 7”")
	}
	current, err := su.Task(c, id)
	if err != nil {
		text, _, err := refuseTask(id, err)
		return replyUnlessErr(c, text, err)
	}
	report := strings.TrimSpace(current.Result.Report)
	switch {
	case !current.Status.Terminal():
		return c.Reply(fmt.Sprintf("任务 %d 尚未结束，状态为“%s”", id, current.Status.Label()))
	case report == "":
		return c.Reply(fmt.Sprintf("任务 %d 没有最终回答，状态为“%s”", id, current.Status.Label()))
	}
	send := replyFunc(c)
	if t.pictures.Wants(report) {
		if done, err := t.pictures.Reply(c, workspace, report, t.pictures.SaveOriginal(c, workspace, "", report), send); done {
			return err
		}
	}
	parts, _ := qqmessage.SplitReply(report, qqmessage.ReplyParts)
	for _, part := range parts {
		if err := send(message.Text(message.EscapeTags(part))); err != nil {
			return err
		}
	}
	return nil
}

func refuseTask(id int64, err error) (string, api.InteractionCode, error) {
	if errors.Is(err, task.ErrNoTask) {
		return fmt.Sprintf("任务 %d 不存在", id), api.InteractionFailed, nil
	}
	text, ok := refusalText(err)
	switch {
	case !ok:
		return "", api.InteractionFailed, err
	case errors.As(err, new(*plugin.Denied)):
		return text, api.InteractionForbidden, nil
	}
	return text, api.InteractionFailed, nil
}

func replyUnlessErr(c *zerino.Ctx, text string, err error) error {
	if err != nil {
		return err
	}
	return c.Reply(text)
}
