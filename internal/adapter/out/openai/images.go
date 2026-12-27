package openai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"net/http"
	"slices"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/lib/apiclient"
)

const (
	imageQuality = "medium"

	// 每个 token 的价格，数值和价目表里每百万 token 的美元数一样，几个模型的价格相同。
	textTokenCost   agent.MicroUSD = 5
	imageTokenCost  agent.MicroUSD = 8
	outputTokenCost agent.MicroUSD = 30

	maxImageBody = 16 << 20
)

var imageSizes = map[string]string{
	"1:1":  "1024x1024",
	"3:4":  "864x1152",
	"4:3":  "1152x864",
	"9:16": "864x1536",
	"16:9": "1536x864",
}

type Images struct {
	api *apiclient.Client
}

func NewImages(userAgent string) *Images {
	return &Images{api: apiclient.New(userAgent, imageStatusError, port.ErrQuota)}
}

type imageRequest struct {
	Model        agent.ImageModel `json:"model"`
	Prompt       string           `json:"prompt"`
	Images       []sourceImage    `json:"images,omitempty"`
	Size         string           `json:"size"`
	Quality      string           `json:"quality"`
	OutputFormat string           `json:"output_format"`
	Background   string           `json:"background,omitempty"`
}

type sourceImage struct {
	ImageURL string `json:"image_url"`
}

type imageResponse struct {
	Data []struct {
		Image []byte `json:"b64_json"`
	} `json:"data"`
	Usage struct {
		InputDetails struct {
			Text  int64 `json:"text_tokens"`
			Image int64 `json:"image_tokens"`
		} `json:"input_tokens_details"`
		Output int64 `json:"output_tokens"`
	} `json:"usage"`
}

func (c *Images) Generate(ctx context.Context, ep port.Endpoint, r port.ImageRequest) ([]byte, agent.MicroUSD, error) {
	path := "/images/generations"
	req := imageRequest{Model: r.Model, Prompt: r.Prompt, Size: sizeOf(r), Quality: imageQuality, OutputFormat: "jpeg"}
	if r.Transparent {
		req.OutputFormat, req.Background = "png", "transparent"
	}
	for _, source := range r.Images {
		path = "/images/edits"
		req.Images = append(req.Images, sourceImage{ImageURL: "data:" + http.DetectContentType(source) + ";base64," + base64.StdEncoding.EncodeToString(source)})
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, 0, fmt.Errorf("编码 OpenAI 的画图请求：%w", err)
	}
	var done imageResponse
	if err := c.api.Post(ctx, ep.BaseURL, path, header(ep.APIKey), body, &done, maxImageBody); err != nil {
		return nil, 0, fmt.Errorf("调用 OpenAI 画图：%w", err)
	}
	if len(done.Data) == 0 || len(done.Data[0].Image) == 0 {
		return nil, 0, fmt.Errorf("%w：响应里没有图片", port.ErrImageRefused)
	}
	drawn := done.Data[0].Image
	if kind := http.DetectContentType(drawn); kind != "image/"+req.OutputFormat {
		return nil, 0, fmt.Errorf("画图服务返回的不是 %s，是 %s", req.OutputFormat, kind)
	}
	cost := textTokenCost*agent.MicroUSD(agent.ClampTokens(done.Usage.InputDetails.Text)) +
		imageTokenCost*agent.MicroUSD(agent.ClampTokens(done.Usage.InputDetails.Image)) +
		outputTokenCost*agent.MicroUSD(agent.ClampTokens(done.Usage.Output))
	return drawn, cost, nil
}

func sizeOf(r port.ImageRequest) string {
	if size, ok := imageSizes[r.AspectRatio]; ok {
		return size
	}
	if len(r.Images) == 0 {
		return imageSizes["1:1"]
	}
	source, _, err := image.DecodeConfig(bytes.NewReader(r.Images[0]))
	if err != nil {
		return "auto"
	}
	return sizeLike(source.Width, source.Height)
}

// 接口只收边长是 16 的倍数、宽高比在 1:3 和 3:1 之间的尺寸，总像素也有下限，所以按原图的比例取大约 100 万像素。
func sizeLike(width, height int) string {
	const pixels, step = 1024 * 1024, 16
	ratio := min(max(float64(width)/float64(height), 1.0/3), 3)
	side := func(length float64) int { return int(math.Round(length/step)) * step }
	return fmt.Sprintf("%dx%d", side(math.Sqrt(pixels*ratio)), side(math.Sqrt(pixels/ratio)))
}

func imageStatusError(status int, body []byte) error {
	e := parseError(body)
	err := fmt.Errorf("状态码 %d，type=%s code=%s param=%s", status, e.Type, e.Code, e.Param)
	var kind error
	switch {
	case e.Code == "moderation_blocked":
		kind = port.ErrImageRefused
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		kind = port.ErrInvalidKey
	case status == http.StatusPaymentRequired, slices.Contains(spendLimitCodes, string(e.Code)):
		kind = port.ErrQuota
	case status == http.StatusTooManyRequests:
		kind = port.ErrRateLimited
	default:
		return err
	}
	return fmt.Errorf("%w：%w", kind, err)
}

var _ port.ImageGenerator = (*Images)(nil)
