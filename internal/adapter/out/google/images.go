package google

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/llmapi"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
)

const (
	// 换尺寸时 imagePrices 里一张图的价格要一起改。
	imageSize    = "1K"
	maxImageBody = 16 << 20
)

// image 是一张图的价格，tokens 是提示和思考的价格。
type imagePrice struct {
	image  agent.MicroUSD
	tokens agent.Rates
}

//nolint:exhaustive // OpenAI 的模型不由这个适配器画。
var imagePrices = map[agent.ImageModel]imagePrice{
	agent.GeminiNanoBanana3:     {33_600, agent.Rates{Input: 1_500_000, Output: 7_500_000}},
	agent.GeminiNanoBanana21:    {33_600, agent.Rates{Input: 1_500_000, Output: 7_500_000}},
	agent.GeminiNanoBananaPro:   {134_000, agent.Rates{Input: 2_000_000, Output: 12_000_000}},
	agent.GeminiNanoBanana2:     {67_000, agent.Rates{Input: 500_000, Output: 3_000_000}},
	agent.GeminiNanoBanana2Lite: {33_600, agent.Rates{Input: 250_000, Output: 1_500_000}},
}

type Images struct {
	client *Client
}

func NewImages(userAgent, clientHeader string) *Images {
	return &Images{client: &Client{api: apiclient.New(userAgent, imageStatusError, port.ErrQuota), clientHeader: clientHeader}}
}

type interactionRequest struct {
	Model          string          `json:"model"`
	Input          []inputPart     `json:"input"`
	ResponseFormat imageFormat     `json:"response_format"`
	SafetySettings []safetySetting `json:"safety_settings"`
	Store          bool            `json:"store"`
}

type inputPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Data     []byte `json:"data,omitempty"`
}

type imageFormat struct {
	Type        string `json:"type"`
	MimeType    string `json:"mime_type"`
	AspectRatio string `json:"aspect_ratio,omitempty"`
	ImageSize   string `json:"image_size"`
	Background  string `json:"background,omitempty"`
}

type safetySetting struct {
	Type      string `json:"type"`
	Threshold string `json:"threshold"`
}

// 这几类过滤默认是关着的，不写的话群里谁都能让机器人画出违规的图。
var safetySettings = []safetySetting{
	{Type: "harassment", Threshold: "block_medium_and_above"},
	{Type: "hate_speech", Threshold: "block_medium_and_above"},
	{Type: "sexually_explicit", Threshold: "block_medium_and_above"},
	{Type: "dangerous_content", Threshold: "block_medium_and_above"},
}

type interaction struct {
	Steps []struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Data []byte `json:"data"`
		} `json:"content"`
	} `json:"steps"`
	Usage struct {
		Input   int64 `json:"total_input_tokens"`
		Thought int64 `json:"total_thought_tokens"`
	} `json:"usage"`
}

func (c *Images) Generate(ctx context.Context, ep port.Endpoint, r port.ImageRequest) ([]byte, agent.MicroUSD, error) {
	input := []inputPart{{Type: "text", Text: r.Prompt}}
	for _, image := range r.Images {
		input = append(input, inputPart{Type: "image", MimeType: http.DetectContentType(image), Data: image})
	}
	path, format := "/v1/interactions", imageFormat{Type: "image", MimeType: "image/jpeg", AspectRatio: r.AspectRatio, ImageSize: imageSize}
	if r.Transparent {
		// background 只有 v1beta 接口认。
		path, format.MimeType, format.Background = "/v1beta/interactions", "image/png", "transparent"
	}
	body, err := json.Marshal(interactionRequest{
		Model:          string(r.Model),
		Input:          input,
		ResponseFormat: format,
		SafetySettings: safetySettings,
		// Store 默认是 true，Google 会把提示词和图片保留 55 天。
		Store: false,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("编码 Google 的画图请求：%w", err)
	}
	var done interaction
	if err := c.client.api.Post(ctx, ep.BaseURL, path, c.client.header(ctx, ep.APIKey), body, &done, maxImageBody); err != nil {
		return nil, 0, fmt.Errorf("调用 Google 画图：%w", err)
	}
	image := done.image()
	if image == nil {
		return nil, 0, fmt.Errorf("%w：响应里没有图片", port.ErrImageRefused)
	}
	if kind := http.DetectContentType(image); kind != format.MimeType {
		return nil, 0, fmt.Errorf("画图服务返回的不是 %s，是 %s", format.MimeType, kind)
	}
	usage := agent.Usage{Input: agent.ClampTokens(done.Usage.Input), Output: agent.ClampTokens(done.Usage.Thought)}
	price := imagePrices[r.Model]
	return image, price.image + agent.Price{Rates: price.tokens}.Cost(usage), nil
}

// 模型可能返回不止一张图，官方 SDK 的 output_image 取的也是最后一张。
func (i interaction) image() []byte {
	var last []byte
	for _, step := range i.Steps {
		if step.Type != "model_output" {
			continue
		}
		for _, c := range step.Content {
			if c.Type == "image" && len(c.Data) > 0 {
				last = c.Data
			}
		}
	}
	return last
}

var imageErrors = map[llmapi.Code]error{
	"authentication":           port.ErrInvalidKey,
	"permission_denied":        port.ErrInvalidKey,
	"payment_required":         port.ErrQuota,
	"quota_exceeded":           port.ErrQuota,
	"safety":                   port.ErrImageRefused,
	"recitation":               port.ErrImageRefused,
	"language":                 port.ErrImageRefused,
	"prohibited_content":       port.ErrImageRefused,
	"spii":                     port.ErrImageRefused,
	"blocklist":                port.ErrImageRefused,
	"jailbreak":                port.ErrImageRefused,
	"image_safety":             port.ErrImageRefused,
	"image_prohibited_content": port.ErrImageRefused,
	"image_recitation":         port.ErrImageRefused,
	"image_other":              port.ErrImageRefused,
	"content_blocked":          port.ErrImageRefused,
	"no_image":                 port.ErrImageRefused,
}

// key 无效这类错误由画图接口前面的网关返回，格式和 generateContent 的错误一样，code 是数字。
func imageStatusError(status int, body []byte) error {
	e := firstError(body)
	err := fmt.Errorf("状态码 %d，code=%s status=%s reason=%s", status, e.Code, e.Status, e.reason())
	kind := imageErrors[e.Code]
	switch {
	case kind != nil:
	case status == http.StatusUnauthorized, status == http.StatusForbidden, e.badKey():
		kind = port.ErrInvalidKey
	case status == http.StatusPaymentRequired, status == http.StatusTooManyRequests && e.spendCapped():
		kind = port.ErrQuota
	case status == http.StatusTooManyRequests:
		kind = port.ErrRateLimited
	default:
		return err
	}
	return fmt.Errorf("%w：%w", kind, err)
}

var _ port.ImageGenerator = (*Images)(nil)
