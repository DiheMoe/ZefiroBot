package port

import (
	"context"
	"errors"

	"github.com/DiheMoe/ZefiroBot/internal/domain/agent"
)

var (
	ErrImageRefused = errors.New("画图服务没有画这张图")
)

// 按 Google 的上限定，OpenAI 的上限更高。
// Google 一次最多收 14 张原图，整个请求不能超过 20 MB，图片用 base64 发送会大三分之一，所以原图加起来最多 14 MB。
const (
	MaxSourceImages = 14
	MaxSourceBytes  = 14 << 20
)

// Images 是要修改或者参考的原图，为空时画一张新图。
// AspectRatio 为空时沿用原图的比例，没有原图时是 1:1。
// Transparent 表示背景要透明，只能用于 agent.DrawsTransparent 的模型。
type ImageRequest struct {
	Model       agent.ImageModel
	Prompt      string
	AspectRatio string
	Images      [][]byte
	Transparent bool
}

type ImageGenerator interface {
	// Generate 返回 JPEG，Transparent 为 true 时返回 PNG，因为 JPEG 存不了透明。
	// key 无效或者没有权限时返回 ErrInvalidKey，额度或者余额用完时返回 ErrQuota，被限流时返回 ErrRateLimited，画图服务没有给出图片时返回 ErrImageRefused，原因可能是内容不允许，也可能是没有画成。
	// 返回的错误里没有 key，也没有画图服务写的说明。
	Generate(ctx context.Context, ep Endpoint, r ImageRequest) (image []byte, cost agent.MicroUSD, err error)
}
