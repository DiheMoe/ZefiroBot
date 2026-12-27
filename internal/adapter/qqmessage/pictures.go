package qqmessage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/api"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/render"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	// 一张图编成 base64 放在请求体里，有好几 MB，比发一条文字慢得多。
	uploadTimeout = 30 * time.Second
	TruncatedNote = "回复过长，后续内容已省略"
	scanNote      = "，扫码查看完整内容"
	qrCodeLabel   = "扫码查看原文"
)

type Originals interface {
	Create(ctx context.Context, title, markdown string) (token string, err error)
}

// Renderer 为 nil 表示没有配置渲染服务，这时需要渲染的内容都按文字发，SendImage 照常发送现成的图片。
// PublicURL 为空表示图片上不放二维码。
type Pictures struct {
	Bot       *zerino.Bot
	Renderer  port.Renderer
	Themes    port.Themes
	Originals Originals
	PublicURL string
}

// DrawAndSend 返回 false 时什么都没有发出去，调用方要改发文字。
// 返回 true 时即使带着错误也不能改发文字，因为发送的结果不确定时图片可能已经发出去了，再发文字会重复。
// 上传或者发送被频控时也返回 true，理由和 Refused 不把频控算作拒收的一样。
// 图片先单独上传，这样分得清上传失败，send 在被动回复被拒收后改发主动消息时也不用再传一次。
func (p *Pictures) DrawAndSend(ctx context.Context, workspace plugin.Workspace, draw func() ([]byte, error), send func(*message.Message) error, failureLog string) (bool, error) {
	if !p.Enabled() {
		return false, nil
	}
	return p.SendImage(ctx, workspace, draw, send, failureLog)
}

// SendImage 不看有没有配置渲染服务，load 取来的是现成的图片，返回值的意思和 DrawAndSend 的一样。
func (p *Pictures) SendImage(ctx context.Context, workspace plugin.Workspace, load func() ([]byte, error), send func(*message.Message) error, failureLog string) (bool, error) {
	image, err := load()
	var uploaded *message.Message
	if err == nil {
		name := "image.jpg"
		if http.DetectContentType(image) == "image/png" {
			name = "image.png"
		}
		uploadCtx, cancel := context.WithTimeout(ctx, uploadTimeout)
		uploaded, err = p.Bot.Upload(uploadCtx, ChatOf(workspace), message.ImageData(name, image))
		cancel()
		if err != nil {
			err = fmt.Errorf("上传图片：%w", err)
		}
		if errors.Is(err, api.ErrRateLimited) {
			return true, err
		}
	}
	if err == nil {
		err = send(uploaded)
		if !Refused(err) {
			return true, err
		}
	}
	p.Warn(ctx, workspace, failureLog, err)
	return false, nil
}

// 只有 Wants 为 true 的内容才能交给 Reply，Reply 自己不检查。
func (p *Pictures) Reply(ctx context.Context, workspace plugin.Workspace, markdown, originalToken string, send func(*message.Message) error) (bool, error) {
	draw := func() ([]byte, error) {
		qr := p.QRCode(originalToken)
		more := TruncatedNote
		if qr.URL != "" {
			more += scanNote
		}
		return p.Fitted(ctx, render.Document{QRCode: qr, Body: strings.TrimSpace(markdown)}, more)
	}
	return p.DrawAndSend(ctx, workspace, draw, send, "回复发不成图片，改发文字")
}

// SaveOriginal 返回的是读原文用的令牌，Reply 和 QRCode 的 originalToken 就是它。
// 令牌为空时图片照样画，只是没有二维码。
func (p *Pictures) SaveOriginal(ctx context.Context, workspace plugin.Workspace, title, markdown string) string {
	if !p.Enabled() || p.PublicURL == "" {
		return ""
	}
	token, err := p.Originals.Create(ctx, title, strings.TrimSpace(markdown))
	if err != nil {
		p.Warn(ctx, workspace, "存原文失败，图片上不放二维码", err)
		return ""
	}
	return token
}

func (p *Pictures) QRCode(originalToken string) render.QRCode {
	if originalToken == "" {
		return render.QRCode{}
	}
	return render.QRCode{URL: p.PublicURL + viewerPath + originalToken, Label: qrCodeLabel}
}

func (p *Pictures) Warn(ctx context.Context, workspace plugin.Workspace, msg string, err error) {
	if ctx.Err() == nil {
		p.Bot.Logger().WarnContext(ctx, msg, "workspace_kind", string(workspace.Kind), "workspace_id", workspace.ID, "error", err)
	}
}
