package llm

import (
	"context"
	"errors"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const outputLimit = 64000

// 压缩模型的 Effort 是空的，因为思考档位是给回答选的。
// 模型目录里查不到的模型按能看图片处理，它其实不能看时服务商会拒收请求，Agent 再把图片换成占位重试。
type ResolvedModel struct {
	port.ModelSetting
	Provider   port.Provider
	Effort     agentrules.Effort
	ImageInput agentrules.ImageInput
	llm        port.LLM
}

func (s *Service) Resolve(ctx context.Context, c port.ModelSetting, effort agentrules.Effort) (ResolvedModel, error) {
	readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	provider, err := s.d.Providers.Provider(readCtx, c.ProviderID)
	cancel()
	if err != nil {
		return ResolvedModel{}, err
	}
	llm, err := s.llm(provider.Protocol)
	if err != nil {
		return ResolvedModel{}, err
	}
	m := ResolvedModel{ModelSetting: c, Provider: provider, llm: llm, Effort: effort, ImageInput: agentrules.ImagesSupported}
	readCtx, cancel = context.WithTimeout(ctx, storeTimeout)
	catalog, err := s.d.Catalog.CatalogModel(readCtx, provider.Protocol, c.Model)
	cancel()
	switch {
	case errors.Is(err, port.ErrNotFound):
	case err != nil:
		return ResolvedModel{}, err
	default:
		if catalog.ImageInput == agentrules.ImagesUnsupported {
			m.ImageInput = agentrules.ImagesUnsupported
		}
		// OpenAI 的接口不报上下文窗口，这时用模型目录里的数字。
		if m.ContextWindow == 0 {
			m.ContextWindow = catalog.ContextWindow
		}
	}
	return m, nil
}

// CompactionFits 返回 false 时调用方要改用回答的模型，这里读不出压缩模型时记下的日志也是这样写的。
func (s *Service) CompactionFits(ctx context.Context, settings port.Settings, workspace plugin.Workspace, system, input string) (ResolvedModel, bool) {
	if settings.Compaction.Model == "" {
		return ResolvedModel{}, false
	}
	m, err := s.Resolve(ctx, settings.Compaction, "")
	if err != nil {
		s.warn(ctx, workspace, "读取压缩模型失败，改用回答的模型", err)
		return ResolvedModel{}, false
	}
	return m, !agentrules.Overflows(m.ContextWindow, int64(agentrules.EstimateTokens(system+input)), m.MaxTokens())
}

func (m ResolvedModel) MaxTokens() int64 {
	if m.MaxOutput > 0 {
		return min(m.MaxOutput, outputLimit)
	}
	return outputLimit
}

func (m ResolvedModel) Endpoint() (port.Endpoint, error) {
	return endpoint(m.Provider)
}

// Complete 不记用量，调用方拿到结果以后要用 Service.RecordCall 记下，调用失败时也一样。
func (m ResolvedModel) Complete(ctx context.Context, req port.LLMRequest) (port.LLMResponse, error) {
	return m.llm.Complete(ctx, req)
}

func (m ResolvedModel) CacheTTL() time.Duration { return m.llm.CacheTTL() }

func (m ResolvedModel) WireVersion() int { return m.llm.WireVersion() }

func (m ResolvedModel) DefersTools() bool { return m.llm.DefersTools(m.Provider.BaseURL, m.Model) }

// 摘要和整理记忆各是一次单独的纯文字请求，用最低的档位，因为输出上限包含思考用的 token，档位高时会写不完。
// 没有给这个模型选档位、又不知道它支持哪些档位时不发档位，因为有的模型不接受任何档位。
func (m ResolvedModel) OneShotRequest(system, input string) (port.LLMRequest, error) {
	ep, err := m.Endpoint()
	if err != nil {
		return port.LLMRequest{}, err
	}
	effort := agentrules.Effort("")
	if m.Effort != "" || m.Efforts != nil {
		effort = agentrules.ClampEffort(agentrules.EffortLow, m.Efforts)
	}
	return port.LLMRequest{
		Endpoint:  ep,
		Model:     m.Model,
		Effort:    effort,
		System:    []string{system},
		Messages:  []agentrules.ModelMessage{{User: []agentrules.Part{{Text: input}}}},
		MaxTokens: m.MaxTokens(),
	}, nil
}
