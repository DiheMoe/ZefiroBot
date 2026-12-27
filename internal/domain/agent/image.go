package agent

import "slices"

type ImageModel string

const (
	GeminiNanoBanana3     ImageModel = "gemini-nano-banana-3"
	GeminiNanoBanana21    ImageModel = "gemini-nano-banana-2.1"
	GeminiNanoBananaPro   ImageModel = "gemini-3-pro-image"
	GeminiNanoBanana2     ImageModel = "gemini-3.1-flash-image"
	GeminiNanoBanana2Lite ImageModel = "gemini-3.1-flash-lite-image"
	GPTImage26Flare       ImageModel = "gpt-image-2.6-flare"
	GPTImage26Sunburst    ImageModel = "gpt-image-2.6-sunburst"
	GPTImage25Flare       ImageModel = "gpt-image-2.5-flare"
	GPTImage25Sunburst    ImageModel = "gpt-image-2.5-sunburst"
)

// 模型要逐个列出，因为服务商的模型列表不说明哪些能画图，也没有价格。
func ImageModelsOf(p Protocol) []ImageModel {
	switch p {
	case Google:
		return []ImageModel{GeminiNanoBanana3, GeminiNanoBanana21, GeminiNanoBananaPro, GeminiNanoBanana2, GeminiNanoBanana2Lite}
	case OpenAI:
		return []ImageModel{GPTImage26Flare, GPTImage26Sunburst, GPTImage25Flare, GPTImage25Sunburst}
	}
	return nil
}

var transparentImageModels = []ImageModel{GeminiNanoBanana3, GPTImage26Flare, GPTImage26Sunburst, GPTImage25Flare, GPTImage25Sunburst}

func DrawsTransparent(m ImageModel) bool { return slices.Contains(transparentImageModels, m) }
