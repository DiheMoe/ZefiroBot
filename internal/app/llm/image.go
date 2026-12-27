package llm

import (
	"cmp"
	"context"
	"slices"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

type DrawingModel struct {
	Name      agentrules.ImageModel
	endpoint  port.Endpoint
	generator port.ImageGenerator
}

func (m DrawingModel) Generate(ctx context.Context, r port.ImageRequest) ([]byte, agentrules.MicroUSD, error) {
	r.Model = m.Name
	return m.generator.Generate(ctx, m.endpoint, r)
}

func (s *Service) imageModels(p agentrules.Protocol) []agentrules.ImageModel {
	if _, ok := s.d.ImageGenerators[p]; !ok {
		return nil
	}
	return agentrules.ImageModelsOf(p)
}

// 几个服务商的协议相同时只用一个，先用默认画图模型的那一个，再按添加的先后。
func (s *Service) DrawingModels(ctx context.Context, settings port.Settings) ([]DrawingModel, error) {
	providers, err := s.d.Providers.Providers(ctx)
	if err != nil {
		return nil, err
	}
	order := func(p port.Provider) int64 {
		if p.ID == settings.Image.ProviderID {
			return 0
		}
		return p.ID
	}
	slices.SortFunc(providers, func(a, b port.Provider) int { return cmp.Compare(order(a), order(b)) })
	var models []DrawingModel
	var used []agentrules.Protocol
	for _, p := range providers {
		ep, err := endpoint(p)
		if err != nil || slices.Contains(used, p.Protocol) {
			continue
		}
		used = append(used, p.Protocol)
		for _, name := range s.imageModels(p.Protocol) {
			models = append(models, DrawingModel{Name: name, endpoint: ep, generator: s.d.ImageGenerators[p.Protocol]})
		}
	}
	return models, nil
}

func (su *SuperUser) SelectImageModel(ctx context.Context, provider string, model agentrules.ImageModel) (ModelSelection, error) {
	p, err := su.s.providerNamed(ctx, provider)
	if err != nil {
		return ModelSelection{}, err
	}
	if _, err := endpoint(p); err != nil {
		return ModelSelection{}, err
	}
	if !slices.Contains(su.s.imageModels(p.Protocol), model) {
		return ModelSelection{}, ErrImageModel
	}
	return su.updateSelection(ctx, func(settings *port.Settings) error {
		settings.Image = port.ImageSetting{ProviderID: p.ID, Model: model}
		return nil
	}, "超级用户选了默认的画图模型", "provider", p.Name, "model", string(model))
}

func (su *SuperUser) ClearImageModel(ctx context.Context) (ModelSelection, error) {
	return su.updateSelection(ctx, func(settings *port.Settings) error {
		settings.Image = port.ImageSetting{}
		return nil
	}, "超级用户去掉了默认的画图模型")
}
