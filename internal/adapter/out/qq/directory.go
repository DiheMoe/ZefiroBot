package qq

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/DiheMoe/ZerinoBot/api"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const directoryTimeout = 5 * time.Second

type Directory struct {
	api *api.Client
}

func NewDirectory(client *api.Client) *Directory {
	return &Directory{api: client}
}

func (d *Directory) WorkspaceName(ctx context.Context, workspace plugin.Workspace) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, directoryTimeout)
	defer cancel()
	var name string
	if workspace.Kind == plugin.Group {
		info, err := d.api.GroupInfo(ctx, workspace.ID)
		if err != nil {
			return "", fmt.Errorf("查群的信息：%w", err)
		}
		name = info.Name
	} else {
		info, err := d.api.UserInfo(ctx, workspace.ID)
		if err != nil {
			return "", fmt.Errorf("查用户的信息：%w", err)
		}
		name = info.Username
	}
	if name = strings.TrimSpace(name); name == "" {
		return "", errors.New("平台没有给出名字")
	}
	return name, nil
}

func (d *Directory) BotAvatar(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, directoryTimeout)
	defer cancel()
	info, err := d.api.BotInfo(ctx)
	if err != nil {
		return "", fmt.Errorf("查机器人的资料：%w", err)
	}
	u, err := url.Parse(info.Avatar)
	if err != nil || info.Avatar == "" {
		return "", errors.New("平台没有给出机器人的头像")
	}
	// 平台给的是边长 100 像素的小图，s 改成 640 能拿到更大的图，这是用官方文档里的示例地址实测的。
	if q := u.Query(); q.Has("s") {
		q.Set("s", "640")
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

var (
	_ port.WorkspaceDirectory = (*Directory)(nil)
	_ port.BotProfile         = (*Directory)(nil)
)
