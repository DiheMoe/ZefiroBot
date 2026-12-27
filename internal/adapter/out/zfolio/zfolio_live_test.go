//go:build live

package zfolio

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/render"
)

func TestARealZfolioDrawsSingleImagesAndListsItsThemes(t *testing.T) {
	url, key := os.Getenv("ZFOLIO_LIVE_URL"), os.Getenv("ZFOLIO_LIVE_API_KEY")
	if url == "" {
		t.Skip("ZFOLIO_LIVE_URL is not set")
	}
	c := New(url, key, "ZefiroBot/live-test")
	ctx := t.Context()
	long := strings.Repeat("## 一节\n\n这一段用来把内容撑到好几页，每一段都有几十个字。\n\n- 第一项\n- 第二项\n\n", 120)

	doc := render.Document{Title: "任务 7 已完成", Badge: "成功", Subtitle: "开发任务，目标：ZefiroBot", Footer: "用时 3 分钟", Body: "正文"}
	if image, err := c.Document(ctx, render.Theme{Template: "card", Palette: "dark"}, doc, render.PNG); err != nil || len(image) == 0 {
		t.Fatalf("Document = %d bytes, %v, want one image", len(image), err)
	}
	rows := "| 日期 | 次数 | 花费 |\n|---|---:|---:|" + strings.Repeat("\n| 12-10 | 12 | $1.23 |", 31)
	if image, err := c.Receipt(ctx, render.Document{Title: "按天统计的用量", Subtitle: "最近 30 天", Footer: "统计于 2026-12-10 12:00", Body: rows}); err != nil || len(image) == 0 {
		t.Fatalf("Receipt with 31 rows = %d bytes, %v, want one image", len(image), err)
	}
	doc.Body = long
	if _, err := c.Document(ctx, render.Theme{}, doc, render.PNG); err == nil {
		t.Fatal("Document drew a document far taller than one image may be")
	}
	if _, err := c.Document(ctx, render.Theme{Template: "no-such-template"}, render.Document{Body: "正文"}, render.PNG); !errors.Is(err, port.ErrNoTemplate) {
		t.Fatalf("Document with an unknown template = %v, want ErrNoTemplate", err)
	}
	if _, err := c.Document(ctx, render.Theme{Template: "brief", Palette: "no-such-palette"}, render.Document{Body: "正文"}, render.PNG); !errors.Is(err, port.ErrNoPalette) {
		t.Fatalf("Document with an unknown palette = %v, want ErrNoPalette", err)
	}
	templates, err := c.Templates(ctx)
	if err != nil || !slices.ContainsFunc(templates, func(t render.Template) bool { return t.Name == "brief" && t.General && t.Palette != "" }) {
		t.Fatalf("Templates = %+v, %v, want the general template brief with its palette", templates, err)
	}
	if palettes, err := c.Palettes(ctx); err != nil || len(palettes) == 0 {
		t.Fatalf("Palettes = %+v, %v, want at least one", palettes, err)
	}
}
