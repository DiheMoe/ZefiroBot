package imagefit

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"slices"

	_ "golang.org/x/image/webp"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

const maxPixels = 50_000_000

var (
	errFormat          = errors.New("不是 JPEG、PNG、GIF 或 WebP 图片")
	errTooManyPixels   = fmt.Errorf("图片超过了 %d 像素", maxPixels)
	errEncodedTooLarge = fmt.Errorf("图片编码以后仍然超过 %d 字节", port.FittedImageLimit)
)

var formats = []string{"jpeg", "png", "gif", "webp"}

// 每张图都要完整解码再编码，不能原样转发，否则会把服务商解不开的编码、动图和 CMYK 的 JPEG 交出去。
func fit(data []byte, maxSide int) (fitted, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	switch {
	case err != nil, !slices.Contains(formats, format), cfg.Width <= 0, cfg.Height <= 0:
		return fitted{}, errFormat
	case cfg.Width > maxPixels/cfg.Height:
		return fitted{}, errTooManyPixels
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return fitted{}, fmt.Errorf("解码图片：%w", err)
	}
	// 要用 src 的尺寸，不能用 cfg 的，因为 GIF 的第一帧可以比 cfg 里的画布小，而 shrink 只会缩小，按画布的尺寸画会留下空白的条纹。
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if long := max(w, h); long > maxSide {
		w, h = max(1, w*maxSide/long), max(1, h*maxSide/long)
	}
	img := shrink(src, w, h)
	if format == "jpeg" {
		img = orient(img, orientation(data))
	}
	return encode(img)
}

type fitted struct {
	Data        []byte `json:"-"`
	ContentType string `json:"content_type"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
}

// shrink 按面积取平均缩到 w×h，一次只转换源图的一行。
// 不能换成 golang.org/x/image/draw 的插值缩放，它要一块“目标宽 × 源图高”的临时缓冲，7000×7000 的图要 350 MB，这里只多用几行的内存。
func shrink(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	row := image.NewRGBA(image.Rect(0, 0, sw, 1))
	// 源图的第 x 列落在目标图的 col[x] 列和下一列上，各占 left[x] 和 right[x]，单位是目标图的一列。
	col, left, right := spans(sw, w)
	line := make([]float64, w*4)
	cur, next := make([]float64, w*4), make([]float64, w*4)
	y := 0
	rows, top, bottom := spans(sh, h)
	for sy := range sh {
		draw.Draw(row, row.Rect, src, image.Pt(b.Min.X, b.Min.Y+sy), draw.Src)
		clear(line)
		for sx := range sw {
			p := row.Pix[sx*4 : sx*4+4]
			blend(line[col[sx]*4:], p, left[sx])
			if right[sx] > 0 {
				blend(line[(col[sx]+1)*4:], p, right[sx])
			}
		}
		for y < rows[sy] {
			store(dst, y, cur)
			cur, next = next, cur
			clear(next)
			y++
		}
		blendLine(cur, line, top[sy])
		if bottom[sy] > 0 {
			blendLine(next, line, bottom[sy])
		}
	}
	store(dst, y, cur)
	return dst
}

func spans(from, to int) (index []int, first, second []float64) {
	index, first, second = make([]int, from), make([]float64, from), make([]float64, from)
	scale := float64(to) / float64(from)
	for i := range from {
		start, end := float64(i)*scale, float64(i+1)*scale
		j := min(int(start), to-1)
		index[i] = j
		first[i] = math.Min(end, float64(j+1)) - start
		if j+1 < to && end > float64(j+1) {
			second[i] = end - float64(j+1)
		}
	}
	return index, first, second
}

func blend(dst []float64, p []uint8, weight float64) {
	for c := range 4 {
		dst[c] += float64(p[c]) * weight
	}
}

func blendLine(dst, line []float64, weight float64) {
	for i, v := range line {
		dst[i] += v * weight
	}
}

func store(dst *image.RGBA, y int, sums []float64) {
	if y >= dst.Rect.Dy() {
		return
	}
	pix := dst.Pix[dst.PixOffset(0, y):]
	for i, v := range sums {
		pix[i] = uint8(min(255, max(0, math.Round(v))))
	}
}

// orientation 读 JPEG 的 APP1 段里 EXIF 的方向标记，1 表示不用转。
func orientation(data []byte) int {
	for i := 2; i+4 <= len(data); {
		marker := data[i+1]
		switch {
		case data[i] != 0xFF, marker == 0xDA, marker == 0xD9:
			return 1
		case marker == 0xFF:
			i++
			continue
		}
		size := int(binary.BigEndian.Uint16(data[i+2:]))
		if size < 2 || i+2+size > len(data) {
			return 1
		}
		if segment := data[i+4 : i+2+size]; marker == 0xE1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
			return exifOrientation(segment[6:])
		}
		i += 2 + size
	}
	return 1
}

func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return 1
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 1
	}
	for k := range int(order.Uint16(tiff[ifd:])) {
		entry := ifd + 2 + 12*k
		if entry+12 > len(tiff) {
			return 1
		}
		if order.Uint16(tiff[entry:]) == 0x0112 {
			if v := int(order.Uint16(tiff[entry+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

func orient(img *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return img
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			sx, sy := x, y
			switch o {
			case 2:
				sx = w - 1 - x
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sy = h - 1 - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			copy(out.Pix[out.PixOffset(x, y):out.PixOffset(x, y)+4], img.Pix[img.PixOffset(sx, sy):])
		}
	}
	return out
}

func encode(img *image.RGBA) (fitted, error) {
	b := img.Bounds()
	result := fitted{Width: b.Dx(), Height: b.Dy()}
	var buf bytes.Buffer
	if !img.Opaque() {
		if err := png.Encode(&buf, img); err != nil {
			return fitted{}, fmt.Errorf("编码 PNG：%w", err)
		}
		if buf.Len() <= port.FittedImageLimit {
			result.Data, result.ContentType = buf.Bytes(), "image/png"
			return result, nil
		}
		white := image.NewRGBA(b)
		draw.Draw(white, b, image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(white, b, img, b.Min, draw.Over)
		img = white
	}
	for _, quality := range []int{85, 70, 50} {
		buf.Reset()
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			return fitted{}, fmt.Errorf("编码 JPEG：%w", err)
		}
		if buf.Len() <= port.FittedImageLimit {
			result.Data, result.ContentType = buf.Bytes(), "image/jpeg"
			return result, nil
		}
	}
	return fitted{}, errEncodedTooLarge
}
