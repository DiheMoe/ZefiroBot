package pluginkey

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/refusal"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const (
	remarkRunes = 20
	// 要比网页请求的期限短。
	checkTimeout = 5 * time.Second
)

var (
	ErrNoPlugin = refusal.New(refusal.NotFound, "插件不存在或者不需要 API Key")
	ErrNoKey    = refusal.New(refusal.NotFound, "该 API Key 不存在")
	ErrRefused  = refusal.New(refusal.Invalid, "该 API Key 无效或者已经被吊销")
	ErrRemark   = refusal.New(refusal.Invalid, fmt.Sprintf("备注最多 %d 个字", remarkRunes))
)

type Deps struct {
	Store   port.PluginKeys
	Plugins []plugin.Plugin
	Logger  *slog.Logger
}

type Service struct {
	d Deps
}

func New(d Deps) *Service {
	return &Service{d: d}
}

type SuperUser struct {
	s     *Service
	actor plugin.Actor
}

func (s *Service) SuperUser(actor plugin.Actor) (*SuperUser, error) {
	if err := plugin.Require(plugin.SuperUserOnly, plugin.Workspace{}, actor); err != nil {
		return nil, err
	}
	return &SuperUser{s: s, actor: actor}, nil
}

type View struct {
	ID         int64
	Last4      string
	Remark     string
	Unreadable bool
	Refused    bool
}

func (su *SuperUser) Keys(ctx context.Context, pluginID string) ([]View, error) {
	if _, err := su.s.keyedPlugin(pluginID); err != nil {
		return nil, err
	}
	keys, err := su.s.d.Store.PluginKeys(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	views := make([]View, len(keys))
	for i, k := range keys {
		views[i] = View{ID: k.ID, Last4: k.Last4, Remark: k.Remark, Unreadable: k.Unreadable, Refused: !k.RefusedAt.IsZero()}
	}
	return views, nil
}

func (su *SuperUser) Add(ctx context.Context, pluginID, secret, remark string) error {
	if err := cmp.Or(agentrules.CheckAPIKey(secret), checkRemark(remark)); err != nil {
		return err
	}
	return su.change(ctx, "超级用户添加了插件的 key", pluginID, secret, func() error {
		return su.s.d.Store.AddPluginKey(ctx, pluginID, secret, remark)
	})
}

func (su *SuperUser) Update(ctx context.Context, pluginID string, id int64, secret, remark string) error {
	if secret != "" {
		if err := agentrules.CheckAPIKey(secret); err != nil {
			return err
		}
	}
	if err := checkRemark(remark); err != nil {
		return err
	}
	return su.change(ctx, "超级用户修改了插件的 key", pluginID, secret, func() error {
		return su.s.d.Store.UpdatePluginKey(ctx, pluginID, id, secret, remark)
	})
}

func (su *SuperUser) Delete(ctx context.Context, pluginID string, id int64) error {
	return su.change(ctx, "超级用户删除了插件的 key", pluginID, "", func() error {
		return su.s.d.Store.DeletePluginKey(ctx, pluginID, id)
	})
}

func (su *SuperUser) change(ctx context.Context, msg, pluginID, secret string, save func() error) error {
	p, err := su.s.keyedPlugin(pluginID)
	if err != nil {
		return err
	}
	if secret != "" {
		checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
		accepted, err := p.CheckAPIKey(checkCtx, secret)
		cancel()
		if err != nil {
			su.s.d.Logger.WarnContext(ctx, "查不出插件的 key 能不能用", "plugin", pluginID, "error", err)
		} else if !accepted {
			return ErrRefused
		}
	}
	err = save()
	if errors.Is(err, port.ErrNotFound) {
		return ErrNoKey
	}
	if err != nil {
		return err
	}
	su.s.d.Logger.InfoContext(ctx, msg, "actor_openid", plugin.ShortID(su.actor.ID), "plugin", pluginID)
	return nil
}

func (s *Service) keyedPlugin(pluginID string) (plugin.Plugin, error) {
	i := slices.IndexFunc(s.d.Plugins, func(p plugin.Plugin) bool { return p.Descriptor.ID == pluginID && p.CheckAPIKey != nil })
	if i < 0 {
		return plugin.Plugin{}, ErrNoPlugin
	}
	return s.d.Plugins[i], nil
}

func checkRemark(remark string) error {
	if utf8.RuneCountInString(remark) > remarkRunes {
		return ErrRemark
	}
	return nil
}
