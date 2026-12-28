package saucenao

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestSavedResultPagesReadIntoTheMostSimilarMatch(t *testing.T) {
	tests := map[string]result{
		"artwork.html": {
			details:    []string{"作者：gunjou row", "作品：touhou", "角色：hakurei reimu"},
			similarity: 93.41,
			links: []string{
				"https://twitter.com/Gunjou_row/status/1494718191352037377",
				"https://danbooru.donmai.us/post/show/5138778",
				"https://gelbooru.com/index.php?page=post&s=view&id=6952498",
			},
		},
		"anime.html": {
			title:      "Gochuumon wa Usagi Desuka?? - 1",
			details:    []string{"原名：ご注文はうさぎですか??", "位置：00:04:40 / 00:23:44"},
			similarity: 82.2,
			links:      []string{"https://anidb.net/anime/11049", "https://myanimelist.net/anime/29787/", "https://anilist.co/anime/21034/"},
		},
		"tweet.html": {
			details:    []string{"发布时间：2016-02-13", "作者：@mizukoshi14"},
			similarity: 87.32,
			links:      []string{"https://twitter.com/i/web/status/698529325495136256"},
		},
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			got := parsed(t, saved(t, name))
			if !strings.HasPrefix(got.thumbnail, "https://img3.saucenao.com/") {
				t.Fatalf("thumbnail = %q, want the picture the page shows", got.thumbnail)
			}
			got.thumbnail = ""
			if !reflect.DeepEqual(*got, want) {
				t.Fatalf("got %+v, want %+v", *got, want)
			}
		})
	}
}

func TestAThumbnailTheSitePixelatesIsLeftOut(t *testing.T) {
	page := strings.ReplaceAll(saved(t, "artwork.html"), `<img id=`, `<img class="pixelated" id=`)
	if got := parsed(t, page); got.thumbnail != "" {
		t.Fatalf("thumbnail = %q, want none", got.thumbnail)
	}
}

func TestResultsBelowTheThresholdAreNotAMatchButAPageWithoutResultsIsAnError(t *testing.T) {
	page := strings.NewReplacer("92.07%", "69.9%", "93.41%", "26.41%").Replace(saved(t, "artwork.html"))
	if got, err := parse([]byte(page)); got != nil || err != nil {
		t.Fatalf("parse = %+v, %v, want no match", got, err)
	}
	if _, err := parse([]byte("<html><body>You need an Image!</body></html>")); err == nil {
		t.Fatal("a page without the result area parsed without an error")
	}
}

func saved(t *testing.T, name string) string {
	t.Helper()
	page, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(page)
}

func parsed(t *testing.T, page string) *result {
	t.Helper()
	r, err := parse([]byte(page))
	if err != nil || r == nil {
		t.Fatalf("parse = %v, %v, want a match", r, err)
	}
	return r
}
