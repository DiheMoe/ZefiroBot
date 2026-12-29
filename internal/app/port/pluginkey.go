package port

import (
	"context"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type PluginKey struct {
	plugin.APIKey
	Last4      string
	Remark     string
	Unreadable bool
}

type PluginKeys interface {
	PluginKeys(ctx context.Context, pluginID string) ([]PluginKey, error)
	AddPluginKey(ctx context.Context, pluginID, secret, remark string) error
	// secret 为空时只改备注，否则 ID 也跟着换，免得旧 key 被拒绝时记到新 key 上。
	UpdatePluginKey(ctx context.Context, pluginID string, id int64, secret, remark string) error
	DeletePluginKey(ctx context.Context, pluginID string, id int64) error
	SetPluginKeyRefused(ctx context.Context, pluginID string, key plugin.APIKey) error
}
