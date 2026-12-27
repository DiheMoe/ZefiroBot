package imagefit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/lib/selfexec"
)

// 一个进程同时只能处理一张图，否则几个工作区同时收到大图时，子进程的内存上限会叠加。
var fitting = make(chan struct{}, 1)

type Fitter struct{}

func New() *Fitter {
	return &Fitter{}
}

// 图片要在有内存硬上限的子进程里解码，因为标准库的解码器不限制内存，一张很大的图片解码时要用到 1 GB。
func (f *Fitter) Fit(ctx context.Context, data []byte, maxSide int) (port.FittedImage, error) {
	select {
	case fitting <- struct{}{}:
		defer func() { <-fitting }()
	case <-ctx.Done():
		return port.FittedImage{}, ctx.Err()
	}
	out, err := selfexec.Run(ctx, bytes.NewReader(data), port.FittedImageLimit+4096, Command, strconv.Itoa(maxSide))
	if err != nil {
		return port.FittedImage{}, fmt.Errorf("处理图片：%w", err)
	}
	header, image, ok := bytes.Cut(out, []byte("\n"))
	var result fitted
	if !ok || json.Unmarshal(header, &result) != nil || len(image) == 0 {
		return port.FittedImage{}, errors.New("处理图片的子进程写出的内容不完整")
	}
	return port.FittedImage{Data: image, ContentType: result.ContentType, Width: result.Width, Height: result.Height}, nil
}

var _ port.ImageFitter = (*Fitter)(nil)
