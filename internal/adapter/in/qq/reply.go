package qq

import (
	zerino "github.com/DiheMoe/ZerinoBot"
	"github.com/DiheMoe/ZerinoBot/message"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/qqmessage"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

func replyFunc(c *zerino.Ctx) func(*message.Message) error {
	return func(m *message.Message) error {
		_, err := c.ReplyMessage(m)
		return err
	}
}

func replyImage(c *zerino.Ctx, p *qqmessage.Pictures, workspace plugin.Workspace, draw func() ([]byte, error), failed string) (bool, error) {
	return p.DrawAndSend(c, workspace, draw, replyFunc(c), failed)
}
