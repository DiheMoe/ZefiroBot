package qq

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	zerino "github.com/DiheMoe/ZerinoBot"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/app/account"
	"github.com/DiheMoe/ZefiroBot/internal/domain/command"
	accessrules "github.com/DiheMoe/ZefiroBot/internal/domain/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

var tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// 只看形状，不查令牌存不存在，这样抄错的令牌和确认码不会进群聊记录，再交给大模型。
func isConfirmArgs(args string) bool {
	fields := strings.Fields(args)
	if len(fields) == 0 || len(fields) > 2 {
		return false
	}
	for _, f := range fields {
		if !tokenShape.MatchString(f) {
			return false
		}
	}
	return true
}

type accountCommands struct {
	svc       *account.Service
	publicURL string
}

// 密码、令牌和确认码都是秘密，这两条命令的参数和回复不写进日志。
func (r *registrar) registerAccount(svc *account.Service, publicURL string) {
	e := &accountCommands{svc: svc, publicURL: publicURL}
	r.handle([]string{command.ResetPassword}, plugin.NoArgs, e.reset)
	r.handle([]string{command.ConfirmReset}, recognizedBy(isConfirmArgs), e.confirm)
}

func (e *accountCommands) reset(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
	plain, name, err := e.svc.ResetPassword(c, workspace, actor)
	if err != nil {
		return err
	}
	text := "网页登录的新密码是 " + plain
	if name != "" {
		text += "\n登录名：" + name + "，也可以使用 OpenID：" + actor.ID
	} else {
		text += "\n登录名（你的 OpenID）：" + actor.ID + "\n登录后可以在“账号设置”页设置账号名，之后也可以用账号名登录"
	}
	if e.publicURL != "" {
		text += "\n登录地址：" + e.publicURL + qqmessage.LoginPath
	}
	hours := int(account.GeneratedPasswordLifetime.Hours())
	text += fmt.Sprintf("\n此密码会保留在聊天记录中，请在 %d 小时内登录并修改，修改前无法使用网页的其他功能。超过 %d 小时未修改时密码失效，需要重新发送“重置密码”。", hours, hours)
	return c.Reply(text + "\n你在所有设备上的网页登录已全部退出。")
}

const confirmPrivateOnlyText = "请在私聊中发送此命令，确认码仅在私聊中提供"

func (e *accountCommands) confirm(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor) error {
	args := strings.Fields(c.Route().Args)
	switch len(args) {
	case 1:
		return e.showResetCode(c, workspace, actor, args[0])
	case 2:
		return e.confirmReset(c, workspace, actor, args[0], args[1])
	}
	return c.Reply("用法：" + command.ConfirmReset + " <令牌>，令牌在网页的“忘记密码”中申请")
}

func (e *accountCommands) showResetCode(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor, token string) error {
	code, err := e.svc.ConfirmationCode(c, workspace, actor, token)
	if errors.Is(err, accessrules.ErrPrivateOnly) {
		return c.Reply(confirmPrivateOnlyText)
	}
	if errors.Is(err, account.ErrNoReset) {
		return c.Reply("令牌无效、已使用或已过期，也可能不是你申请的，或申请时填写的账号名、OpenID 有误，请在网页上重新申请。如果还没有网页账号，请发送“重置密码”")
	}
	if err != nil {
		return err
	}
	// 命令单独发一条，手机上长按复制的是整条消息。
	err = c.Reply("有人在网页上申请将你的网页登录密码重置为申请时填写的密码。确认后，知道该密码的人可以用你的身份登录网页管理界面。\n" +
		"仅当你本人刚刚在网页上申请过时，才将下一条消息原样发回。如果是他人要求你发送的，请勿发送。")
	if err != nil {
		return err
	}
	return c.Reply(command.ConfirmReset + " " + token + " " + code)
}

func (e *accountCommands) confirmReset(c *zerino.Ctx, workspace plugin.Workspace, actor plugin.Actor, token, code string) error {
	err := e.svc.ConfirmReset(c, workspace, actor, token, code)
	switch {
	case errors.Is(err, accessrules.ErrPrivateOnly):
		return c.Reply(confirmPrivateOnlyText)
	case errors.Is(err, account.ErrNoReset):
		return c.Reply("令牌或确认码无效、已使用或已过期，请在网页上重新申请")
	case errors.Is(err, account.ErrRateLimited):
		return c.Reply(fmt.Sprintf("确认码错误次数过多，请 %d 分钟后在网页上重新申请", int(account.AttemptWindow.Minutes())))
	case err != nil:
		return err
	}
	return c.Reply("网页登录密码已重置，你在所有设备上的网页登录已全部退出。如果不是你本人申请的，请立即发送“重置密码”")
}
