package imagefit

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"strconv"
	"strings"
	"testing"
)

// Fitter 会把测试程序自己当作处理图片的子进程启动，所以 TestMain 要先看是不是子进程。
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == Command {
		// -race 编译的测试程序一启动就映射了 300 多 MiB，所以上限从子进程已经用了的算起，再多给 64 MiB。
		if err := run(os.Args[2:], dataSegment()+64<<20); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func dataSegment() uint64 {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		panic(err)
	}
	for line := range strings.Lines(string(status)) {
		if kib, ok := strings.CutPrefix(line, "VmData:"); ok {
			n, err := strconv.ParseUint(strings.Fields(kib)[0], 10, 64)
			if err != nil {
				panic(err)
			}
			return n << 10
		}
	}
	panic("/proc/self/status 里没有 VmData")
}

func filled(w, h int, at func(x, y int) color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, at(x, y))
		}
	}
	return img
}

func encoded(t *testing.T, img image.Image, f func(*bytes.Buffer, image.Image) error) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := f(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func withOrientation(data []byte, o uint16) []byte {
	tiff := []byte("MM\x00*\x00\x00\x00\x08\x00\x01")
	tiff = binary.BigEndian.AppendUint16(tiff, 0x0112)
	tiff = binary.BigEndian.AppendUint16(tiff, 3)
	tiff = binary.BigEndian.AppendUint32(tiff, 1)
	tiff = binary.BigEndian.AppendUint16(tiff, o)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	segment := append([]byte("Exif\x00\x00"), tiff...)
	app1 := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(segment)+2))
	return append(append(append([]byte{0xFF, 0xD8}, app1...), segment...), data[2:]...)
}

func TestEveryImageIsDecodedShrunkTurnedUprightAndEncodedAgain(t *testing.T) {
	asJPEG := func(b *bytes.Buffer, img image.Image) error { return jpeg.Encode(b, img, nil) }
	asPNG := func(b *bytes.Buffer, img image.Image) error { return png.Encode(b, img) }
	red, blue := color.RGBA{220, 20, 20, 255}, color.RGBA{20, 20, 220, 255}
	solid := func(c color.Color) func(int, int) color.Color { return func(int, int) color.Color { return c } }
	halves := filled(300, 200, func(x, _ int) color.Color {
		if x < 150 {
			return red
		}
		return blue
	})
	smallFrame := func(b *bytes.Buffer, img image.Image) error {
		frame := image.NewPaletted(image.Rect(80, 80, 120, 110), color.Palette{img.At(0, 0)})
		return gif.EncodeAll(b, &gif.GIF{Image: []*image.Paletted{frame}, Delay: []int{0}, Config: image.Config{Width: 200, Height: 200}})
	}
	tests := []struct {
		name        string
		data        []byte
		contentType string
		width       int
		height      int
		top         color.RGBA
	}{
		{"a small JPEG", encoded(t, filled(400, 300, solid(red)), asJPEG), "image/jpeg", 400, 300, red},
		{"a wide photo", encoded(t, filled(3136, 1000, solid(red)), asJPEG), "image/jpeg", 1568, 500, red},
		{"a tall transparent PNG", encoded(t, filled(1000, 3136, solid(color.RGBA{})), asPNG), "image/png", 500, 1568, color.RGBA{}},
		{"a GIF whose first frame is smaller than its canvas", encoded(t, filled(1, 1, solid(blue)), smallFrame), "image/jpeg", 40, 30, blue},
		{"a photo taken upright", withOrientation(encoded(t, halves, asJPEG), 6), "image/jpeg", 200, 300, red},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fit(tt.data, 1568)
			if err != nil {
				t.Fatal(err)
			}
			img, format, err := image.Decode(bytes.NewReader(got.Data))
			if err != nil || "image/"+format != tt.contentType || got.ContentType != tt.contentType ||
				img.Bounds().Dx() != tt.width || img.Bounds().Dy() != tt.height || got.Width != tt.width || got.Height != tt.height {
				t.Fatalf("fit = %s %dx%d, data %s %v, %v, want %s %dx%d", got.ContentType, got.Width, got.Height, format, img.Bounds(), err, tt.contentType, tt.width, tt.height)
			}
			if c := color.RGBAModel.Convert(img.At(tt.width/2, 5)).(color.RGBA); !near(c, tt.top) {
				t.Fatalf("top of the image is %v, want about %v", c, tt.top)
			}
			if bytes.Equal(got.Data, tt.data) {
				t.Fatal("the image was passed through without being encoded again")
			}
		})
	}
}

func near(a, b color.RGBA) bool {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return d(a.R, b.R) < 24 && d(a.G, b.G) < 24 && d(a.B, b.B) < 24 && d(a.A, b.A) < 24
}

func TestAnImageFittedInTheChildProcessComesBackReadyToSend(t *testing.T) {
	data := encoded(t, filled(400, 300, func(int, int) color.Color { return color.RGBA{220, 20, 20, 255} }),
		func(b *bytes.Buffer, img image.Image) error { return jpeg.Encode(b, img, nil) })

	got, err := New().Fit(context.Background(), data, 1568)

	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.Decode(bytes.NewReader(got.Data))
	if err != nil || format != "jpeg" || got.ContentType != "image/jpeg" ||
		img.Bounds().Dx() != 400 || img.Bounds().Dy() != 300 || got.Width != 400 || got.Height != 300 {
		t.Fatalf("Fit = %s %dx%d, data %s %v, %v, want a decodable 400x300 JPEG", got.ContentType, got.Width, got.Height, format, img.Bounds(), err)
	}
}

func TestAnImageWhoseDecodingOutgrowsTheMemoryLimitFailsOnlyInTheChildProcess(t *testing.T) {
	big := image.NewNRGBA(image.Rect(0, 0, 7000, 7000))
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, big); err != nil {
		t.Fatal(err)
	}

	_, err := New().Fit(context.Background(), buf.Bytes(), 1568)

	if err == nil {
		t.Fatal("Fit = nil, want an error because decoding needs far more memory than the child may use")
	}
}
