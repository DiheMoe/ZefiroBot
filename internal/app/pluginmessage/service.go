package pluginmessage

import (
	"context"
	"fmt"

	"github.com/DiheMoe/ZefiroBot/internal/app/member"
	"github.com/DiheMoe/ZefiroBot/internal/app/pluginaccess"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type Deps struct {
	Access  *pluginaccess.Service
	Members *member.Service
	Out     port.PluginMessages
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	return &Service{d: d}
}

func (s *Service) Send(ctx context.Context, pluginID string, m plugin.Outgoing) error {
	on, err := s.d.Access.Enabled(ctx, m.Workspace, pluginID)
	switch {
	case err != nil:
		return fmt.Errorf("查插件 %s 在工作区里开着没有：%w", pluginID, err)
	case !on:
		return fmt.Errorf("%w：插件已关闭", plugin.ErrNotDelivered)
	}
	if m.OnBehalfOf != "" {
		banned, err := s.d.Members.Banned(ctx, m.OnBehalfOf)
		switch {
		case err != nil:
			return fmt.Errorf("查插件 %s 的消息的作者有没有被封禁：%w", pluginID, err)
		case banned:
			return fmt.Errorf("%w：作者已被封禁", plugin.ErrNotDelivered)
		}
	}
	return s.d.Out.Send(ctx, pluginID, m)
}
