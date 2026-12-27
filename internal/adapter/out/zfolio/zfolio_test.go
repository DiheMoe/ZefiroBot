package zfolio

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/render"
)

const key = "zfolio-secret-0123456789"

var (
	first  = append([]byte("\x89PNG\r\n\x1a\n"), "first"...)
	second = append([]byte("\x89PNG\r\n\x1a\n"), "second"...)
)

type call struct {
	line          string
	authorization string
	accept        string
	body          map[string]any
}

type recorder struct {
	mu    sync.Mutex
	calls []call
}

func (r *recorder) record(req *http.Request) {
	c := call{line: req.Method + " " + req.URL.RequestURI(), authorization: req.Header.Get("Authorization"), accept: req.Header.Get("Accept")}
	data, _ := io.ReadAll(req.Body)
	_ = json.Unmarshal(data, &c.body)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, c)
}

func pagesJSON(images ...[]byte) string {
	pages := make([]map[string]any, len(images))
	for i, image := range images {
		pages[i] = map[string]any{"index": i + 1, "total": len(images), "width": 1560, "height": 2600, "format": "png", "data": base64.StdEncoding.EncodeToString(image)}
	}
	out, _ := json.Marshal(map[string]any{"mode": "paginate", "pages": pages, "truncated": false, "durationMs": 400, "fromCache": false})
	return string(out)
}

func TestRequestsCarryTheKeyTheThemeTheSlotsAndTheQRCodeAndTheImageIsDecoded(t *testing.T) {
	rec := &recorder{}
	replies := map[string]string{
		"GET /v1/templates": `{"defaultTemplate":"brief","templates":[
			{"name":"brief","description":"简报","source":"builtin","general":true,"defaultPalette":"light"},
			{"name":"receipt","description":"小票","source":"builtin","general":false,"defaultPalette":"warm-paper"},
			{"name":"old","description":"旧版本的模板","source":"external","defaultPalette":"light"}]}`,
		"GET /v1/palettes": `{"palettes":[{"name":"light","description":"浅色","isDark":false},{"name":"dark","description":"深色","isDark":true}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		if reply, ok := replies[r.Method+" "+r.URL.RequestURI()]; ok {
			_, _ = io.WriteString(w, reply)
			return
		}
		_, _ = io.WriteString(w, pagesJSON(first))
	}))
	defer srv.Close()
	c := New(srv.URL+"/", key, "ZefiroBot/test")
	ctx := t.Context()

	qr := render.QRCode{URL: "https://bot.example/documents/AAAAAAAAAAAAAAAAAAAAAA", Label: "扫码查看原文"}
	doc := render.Document{Title: "任务 7 已完成", Badge: "成功", Subtitle: "开发任务，目标：ZefiroBot", Footer: "用时 3 分钟", QRCode: qr, Body: "正文"}
	if image, err := c.Document(ctx, render.Theme{Template: "card", Palette: "dark"}, doc, render.PNG); err != nil || !reflect.DeepEqual(image, first) {
		t.Fatalf("Document = %q, %v, want the one image decoded", image, err)
	}
	doc.Title, doc.QRCode = "按天统计的用量", render.QRCode{}
	if image, err := c.Receipt(ctx, doc); err != nil || !reflect.DeepEqual(image, first) {
		t.Fatalf("Receipt = %q, %v, want the one image decoded", image, err)
	}
	templates, err := c.Templates(ctx)
	wantTemplates := []render.Template{
		{Name: "brief", Palette: "light", General: true, Default: true},
		{Name: "receipt", Palette: "warm-paper"},
		{Name: "old", Palette: "light"},
	}
	if err != nil || !reflect.DeepEqual(templates, wantTemplates) {
		t.Fatalf("Templates = %+v, %v, want %+v", templates, err, wantTemplates)
	}
	palettes, err := c.Palettes(ctx)
	if wantPalettes := []render.Palette{{Name: "light"}, {Name: "dark"}}; err != nil || !reflect.DeepEqual(palettes, wantPalettes) {
		t.Fatalf("Palettes = %+v, %v, want %+v", palettes, err, wantPalettes)
	}

	wantLines := []string{"POST /v1/render", "POST /v1/render", "GET /v1/templates", "GET /v1/palettes"}
	if len(rec.calls) != len(wantLines) {
		t.Fatalf("%d requests, want %d", len(rec.calls), len(wantLines))
	}
	for i, call := range rec.calls {
		if call.line != wantLines[i] || call.authorization != "Bearer "+key || call.accept != "application/json" {
			t.Fatalf("request %d = %s with Authorization %q and Accept %q, want %s with the key and a JSON answer", i, call.line, call.authorization, call.accept, wantLines[i])
		}
	}
	for _, call := range rec.calls[:2] {
		delete(call.body, "output")
	}
	wantQR := map[string]any{"url": "https://bot.example/documents/AAAAAAAAAAAAAAAAAAAAAA", "label": "扫码查看原文"}
	wantSingle := map[string]any{
		"markdown": "正文", "template": "card", "palette": "dark", "parseFrontmatter": false,
		"meta": map[string]any{"title": "任务 7 已完成", "badge": "成功", "subtitle": "开发任务，目标：ZefiroBot", "footer": "用时 3 分钟", "qrcode": wantQR},
	}
	if !reflect.DeepEqual(rec.calls[0].body, wantSingle) {
		t.Fatalf("single request = %v, want %v", rec.calls[0].body, wantSingle)
	}
	wantReceipt := map[string]any{
		"markdown": "正文", "template": "receipt", "parseFrontmatter": false,
		"meta": map[string]any{"title": "按天统计的用量", "badge": "成功", "subtitle": "开发任务，目标：ZefiroBot", "footer": "用时 3 分钟"},
	}
	if !reflect.DeepEqual(rec.calls[1].body, wantReceipt) {
		t.Fatalf("receipt request = %v, want %v", rec.calls[1].body, wantReceipt)
	}
}

func TestFailuresAreNotRepeatedAndTellAMissingTemplateOrPaletteOrTooTallContentFromTheRest(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"unknown template", http.StatusNotFound, `{"code":"TEMPLATE_NOT_FOUND","message":"未找到模板 gone"}`, port.ErrNoTemplate},
		{"unknown palette", http.StatusBadRequest, `{"code":"PALETTE_NOT_FOUND","message":"未找到配色方案 gone"}`, port.ErrNoPalette},
		{"too tall", http.StatusUnprocessableEntity, `{"code":"CONTENT_TOO_TALL","message":"内容高度 9000px 超过单图上限 5200px"}`, port.ErrTooTall},
		{"rendering failed", http.StatusInternalServerError, `{"code":"RENDER_FAILED","message":"渲染页面失败，令牌是 ` + key + `"}`, nil},
		{"image that is not a PNG", http.StatusOK, pagesJSON([]byte("GIF89a")), nil},
		{"no image", http.StatusOK, `{"pages":[],"truncated":false}`, nil},
		{"more than one image", http.StatusOK, pagesJSON(first, second), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recorder{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec.record(r)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			_, err := New(srv.URL, key, "ZefiroBot/test").Document(t.Context(), render.Theme{Template: "gone"}, render.Document{Body: "正文"}, render.PNG)

			if err == nil || strings.Contains(err.Error(), key) {
				t.Fatalf("error = %v, want an error without the key", err)
			}
			for _, sentinel := range []error{port.ErrNoTemplate, port.ErrNoPalette, port.ErrTooTall} {
				if errors.Is(err, sentinel) != (sentinel == tt.want) {
					t.Fatalf("error = %v, want it to match only %v", err, tt.want)
				}
			}
			if len(rec.calls) != 1 {
				t.Fatalf("%d requests, want the failed request sent once", len(rec.calls))
			}
		})
	}
}
