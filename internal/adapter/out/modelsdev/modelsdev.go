package modelsdev

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
)

const totalTimeout = 60 * time.Second

type Client struct {
	api    *apiclient.Client
	url    string
	logger *slog.Logger
}

func New(url, userAgent string, logger *slog.Logger) *Client {
	return &Client{api: apiclient.New(userAgent, statusError, nil), url: url, logger: logger}
}

type response struct {
	Anthropic provider `json:"anthropic"`
	OpenAI    provider `json:"openai"`
	Google    provider `json:"google"`
}

// cost、limit 和 modalities 要留着原文逐个解析，否则一个模型的格式不对时，整次拉取都会失败。
type provider struct {
	Models map[string]struct {
		Cost       json.RawMessage `json:"cost"`
		Limit      json.RawMessage `json:"limit"`
		Modalities json.RawMessage `json:"modalities"`
	} `json:"models"`
}

type cost struct {
	rates
	Tiers []tier `json:"tiers"`
}

type rates struct {
	Input      json.Number `json:"input"`
	Output     json.Number `json:"output"`
	Reasoning  json.Number `json:"reasoning"`
	CacheRead  json.Number `json:"cache_read"`
	CacheWrite json.Number `json:"cache_write"`
}

type tier struct {
	rates
	Tier struct {
		Type string `json:"type"`
		Size int64  `json:"size"`
	} `json:"tier"`
}

func statusError(status int, _ []byte) error {
	return fmt.Errorf("状态码 %d", status)
}

func (c *Client) FetchCatalog(ctx context.Context) ([]port.CatalogModel, error) {
	ctx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()
	var resp response
	if err := c.api.Get(ctx, c.url, "", nil, &resp); err != nil {
		return nil, err
	}
	var out []port.CatalogModel
	for protocol, p := range map[agent.Protocol]provider{agent.Anthropic: resp.Anthropic, agent.OpenAI: resp.OpenAI, agent.Google: resp.Google} {
		for model, m := range p.Models {
			if len(m.Cost) == 0 || string(m.Cost) == "null" {
				continue
			}
			price, err := priceOf(protocol, m.Cost)
			if err != nil {
				// 模型名和错误里的数字、档位的类型都照抄 models.dev 的数据，可能有几 MB。
				c.logger.WarnContext(ctx, "跳过 models.dev 上价格不合法的模型", "protocol", string(protocol), "model", apiclient.Clip(model), "error", apiclient.Clip(err.Error()))
				continue
			}
			out = append(out, port.CatalogModel{
				Protocol:      protocol,
				Model:         model,
				Price:         price,
				ContextWindow: contextWindow(m.Limit),
				ImageInput:    imageInput(m.Modalities),
			})
		}
	}
	return out, nil
}

// 有 limit.input 时要用它，它是输入的上限，目录里 OpenAI 的模型的 limit.input 比 limit.context 小。
// 用上下文窗口的地方都把输入和输出上限加起来和窗口比较，所以用较小的 limit.input 只会偏保守。
func contextWindow(raw json.RawMessage) int64 {
	var limit struct {
		Context int64 `json:"context"`
		Input   int64 `json:"input"`
	}
	if json.Unmarshal(raw, &limit) != nil {
		return 0
	}
	if limit.Input > 0 {
		return limit.Input
	}
	return max(limit.Context, 0)
}

func imageInput(raw json.RawMessage) agent.ImageInput {
	var modalities struct {
		Input []string `json:"input"`
	}
	switch {
	case json.Unmarshal(raw, &modalities) != nil, modalities.Input == nil:
		return agent.ImagesUnknown
	case slices.Contains(modalities.Input, "image"):
		return agent.ImagesSupported
	}
	return agent.ImagesUnsupported
}

func priceOf(protocol agent.Protocol, raw json.RawMessage) (agent.Price, error) {
	var c cost
	if err := json.Unmarshal(raw, &c); err != nil {
		return agent.Price{}, fmt.Errorf("解析 cost：%w", err)
	}
	base, err := c.convert(protocol)
	if err != nil {
		return agent.Price{}, err
	}
	p := agent.Price{Rates: base}
	for _, t := range c.Tiers {
		if t.Tier.Type != "context" || t.Tier.Size <= 0 {
			return agent.Price{}, fmt.Errorf("不认识的档位，type=%s size=%d", t.Tier.Type, t.Tier.Size)
		}
		r, err := t.convert(protocol)
		if err != nil {
			return agent.Price{}, fmt.Errorf("门槛 %d 的档位：%w", t.Tier.Size, err)
		}
		p.Tiers = append(p.Tiers, agent.Tier{Above: t.Tier.Size, Rates: r})
	}
	slices.SortFunc(p.Tiers, func(a, b agent.Tier) int { return cmp.Compare(a.Above, b.Above) })
	return p, nil
}

func (r rates) convert(protocol agent.Protocol) (agent.Rates, error) {
	// 两项都没有时宁可不定价，都记成 0 美元的话，预算不算这个模型的花费，也不会提醒它未定价。
	if r.Input == "" && r.Output == "" {
		return agent.Rates{}, errors.New("没有 input 和 output 的价格")
	}
	var out agent.Rates
	fields := []struct {
		name string
		in   json.Number
		out  *agent.MicroUSD
	}{
		{"input", r.Input, &out.Input},
		{"output", r.Output, &out.Output},
		{"cache_read", r.CacheRead, &out.CacheRead},
		{"cache_write", r.CacheWrite, &out.CacheWrite},
	}
	for _, f := range fields {
		if f.in == "" {
			continue
		}
		v, ok := agent.ParseUSD(f.in.String())
		if !ok {
			return agent.Rates{}, fmt.Errorf("%s 的值 %s 不合法", f.name, f.in)
		}
		*f.out = v
	}
	// 思考另有价格时宁可不定价，因为适配器把思考用的 token 算进输出，按输出计算会算错。
	if r.Reasoning != "" {
		if v, ok := agent.ParseUSD(r.Reasoning.String()); !ok || v != out.Output {
			return agent.Rates{}, fmt.Errorf("reasoning 的价格 %s 和 output 的不同", r.Reasoning)
		}
	}
	// models.dev 没有 1 小时缓存写入的价格，Anthropic 按输入价格的 2 倍收。
	// 另外两种协议的用量里没有 1 小时缓存写入。
	if protocol == agent.Anthropic {
		out.CacheWrite1h = 2 * out.Input
		if out.CacheWrite1h > agent.MaxUSD {
			return agent.Rates{}, fmt.Errorf("推算出的 1 小时缓存写入 %s 超出上限", out.CacheWrite1h.Exact())
		}
	}
	return out, nil
}

var _ port.CatalogSource = (*Client)(nil)
