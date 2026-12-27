package postgres_test

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/lib/pgtest"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/qa"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/qa/postgres"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Run(m, os.Getenv("ZEFIRO_NO_DOCKER")))
}

func newPairs(t *testing.T) *postgres.Pairs {
	return postgres.New(pgtest.NewDatabase(t, "qa", postgres.Migrations))
}

var (
	group = plugin.Workspace{Kind: plugin.Group, ID: "g"}
	other = plugin.Workspace{Kind: plugin.Group, ID: "h"}
	png   = plugin.Image{ContentType: "image/png", Data: []byte("\x89PNG\r\n\x1a\none")}
	gif   = plugin.Image{ContentType: "image/gif", Data: []byte("GIF89a two")}
)

func set(t *testing.T, s *postgres.Pairs, workspace plugin.Workspace, owner string, p qa.Pair) {
	t.Helper()
	if err := s.Set(t.Context(), workspace, owner, p, func(qa.Usage) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func answer(t *testing.T, s *postgres.Pairs, workspace plugin.Workspace, asker, question string) string {
	t.Helper()
	p, ok, err := s.Find(t.Context(), workspace, asker, question)
	switch {
	case err != nil:
		t.Fatal(err)
	case !ok:
		return ""
	}
	return p.Answer
}

func TestAPersonalPairAnswersOnlyItsOwnerAndBeforeTheGroupWideOne(t *testing.T) {
	s := newPairs(t)
	set(t, s, group, "", qa.Pair{Question: "吃什么", Answer: "大家吃火锅"})
	set(t, s, group, "u", qa.Pair{Question: "吃什么", Answer: "你吃面"})
	set(t, s, group, "u", qa.Pair{Question: "睡多久", Answer: "八小时"})

	tests := []struct {
		workspace plugin.Workspace
		asker     string
		question  string
		want      string
	}{
		{group, "u", "吃什么", "你吃面"},
		{group, "v", "吃什么", "大家吃火锅"},
		{group, "u", "睡多久", "八小时"},
		{group, "v", "睡多久", ""},
		{other, "u", "吃什么", ""},
	}
	for _, tt := range tests {
		if got := answer(t, s, tt.workspace, tt.asker, tt.question); got != tt.want {
			t.Errorf("%s asking %q in %s got %q, want %q", tt.asker, tt.question, tt.workspace.ID, got, tt.want)
		}
	}
}

func TestAQuestionMatchesAndIsDeletedWhateverItsCaseButNotAsAPattern(t *testing.T) {
	s := newPairs(t)
	set(t, s, group, "", qa.Pair{Question: "Hello World", Answer: "hi"})

	if got := answer(t, s, group, "u", "hello WORLD"); got != "hi" {
		t.Fatalf("asking in another case got %q, want hi", got)
	}
	for _, pattern := range []string{"hello%", "hello_world"} {
		if got := answer(t, s, group, "u", pattern); got != "" {
			t.Fatalf("asking %q got %q, want no answer", pattern, got)
		}
	}
	if deleted, err := s.Delete(t.Context(), group, "", "HELLO world"); err != nil || !deleted {
		t.Fatalf("deleting in another case = %t, %v, want deleted", deleted, err)
	}
	if got := answer(t, s, group, "u", "Hello World"); got != "" {
		t.Fatalf("asking after the delete got %q, want no answer", got)
	}
}

func TestSettingAQuestionAgainReplacesItsAnswerAndItsImages(t *testing.T) {
	s := newPairs(t)
	set(t, s, group, "u", qa.Pair{Question: "猫", Answer: "看图", Images: []plugin.Image{png, gif}})
	set(t, s, group, "u", qa.Pair{Question: "猫", Answer: "只有一张", Images: []plugin.Image{gif}})
	set(t, s, group, "u", qa.Pair{Question: "狗", Answer: "没有图", Images: []plugin.Image{png}})
	set(t, s, group, "u", qa.Pair{Question: "狗", Answer: "还是没有图"})

	p, ok, err := s.Find(t.Context(), group, "u", "猫")
	if err != nil || !ok || p.Answer != "只有一张" || len(p.Images) != 1 || p.Images[0].ContentType != gif.ContentType || !bytes.Equal(p.Images[0].Data, gif.Data) {
		t.Fatalf("pair = %q with %d images, %t, %v, want the second answer with only its GIF", p.Answer, len(p.Images), ok, err)
	}
	if p, ok, err := s.Find(t.Context(), group, "u", "狗"); err != nil || !ok || p.Answer != "还是没有图" || len(p.Images) != 0 {
		t.Fatalf("pair = %q with %d images, %t, %v, want the second answer without images", p.Answer, len(p.Images), ok, err)
	}
	if questions, err := s.Questions(t.Context(), group, "u"); err != nil || !slices.Equal(questions, []string{"猫", "狗"}) {
		t.Fatalf("questions = %q, %v, want each question once", questions, err)
	}
}

func TestDeletingAllPairsOfAWorkspaceLeavesOtherWorkspacesAlone(t *testing.T) {
	s := newPairs(t)
	set(t, s, group, "", qa.Pair{Question: "a", Answer: "1"})
	set(t, s, group, "u", qa.Pair{Question: "b", Answer: "2", Images: []plugin.Image{png}})
	set(t, s, other, "", qa.Pair{Question: "a", Answer: "3"})
	set(t, s, other, "u", qa.Pair{Question: "b", Answer: "4"})

	if n, err := s.DeleteAll(t.Context(), group); err != nil || n != 2 {
		t.Fatalf("deleted %d pairs, %v, want the 2 in the group", n, err)
	}
	if n, err := s.Count(t.Context(), group); err != nil || n != 0 {
		t.Fatalf("%d pairs left in the group, %v, want none", n, err)
	}
	if got := answer(t, s, other, "u", "b") + answer(t, s, other, "v", "a"); got != "43" {
		t.Fatalf("answers in the other group = %q, want both kept", got)
	}
}

var errFull = errors.New("full")

func TestPairsSetConcurrentlyAreAdmittedOneAfterAnother(t *testing.T) {
	s := newPairs(t)
	const limit, n = 3, 8
	admit := func(used qa.Usage) error {
		if used.Pairs >= limit {
			return errFull
		}
		return nil
	}
	var wg sync.WaitGroup
	var stored, refused atomic.Int32
	for _, owner := range []string{"u", ""} {
		for i := range n {
			wg.Go(func() {
				switch err := s.Set(t.Context(), group, owner, qa.Pair{Question: "q" + strconv.Itoa(i), Answer: "a"}, admit); {
				case err == nil:
					stored.Add(1)
				case errors.Is(err, errFull):
					refused.Add(1)
				default:
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	if stored.Load() != 2*limit || refused.Load() != 2*(n-limit) {
		t.Fatalf("stored %d pairs and refused %d, want %d of each owner's %d stored", stored.Load(), refused.Load(), limit, n)
	}
	questions, err := s.Questions(t.Context(), group, "u")
	if err != nil || len(questions) != limit {
		t.Fatalf("questions of u = %q, %v, want the %d admitted ones", questions, err, limit)
	}
}

func TestTheUsageLeavesOutTheReplacedPairAndCountsOnlyAPersonsImagesInEveryWorkspace(t *testing.T) {
	s := newPairs(t)
	images := func(sizes ...int) []plugin.Image {
		var out []plugin.Image
		for _, n := range sizes {
			out = append(out, plugin.Image{ContentType: "image/png", Data: make([]byte, n)})
		}
		return out
	}
	for _, owner := range []string{"u", ""} {
		set(t, s, group, owner, qa.Pair{Question: "猫", Images: images(1, 2)})
		set(t, s, group, owner, qa.Pair{Question: "狗", Images: images(4)})
		set(t, s, group, owner, qa.Pair{Question: "鸟", Answer: "没有图"})
		set(t, s, other, owner, qa.Pair{Question: "猫", Images: images(8)})
	}
	set(t, s, group, "v", qa.Pair{Question: "猫", Images: images(16)})

	tests := []struct {
		owner    string
		question string
		want     qa.Usage
	}{
		{"u", "鱼", qa.Usage{Pairs: 3, ImageBytes: 15}},
		{"u", "猫", qa.Usage{Pairs: 2, ImageBytes: 12}},
		{"", "鱼", qa.Usage{Pairs: 3, ImageBytes: 7}},
		{"", "猫", qa.Usage{Pairs: 2, ImageBytes: 4}},
		{"w", "猫", qa.Usage{}},
	}
	for _, tt := range tests {
		var got qa.Usage
		err := s.Set(t.Context(), group, tt.owner, qa.Pair{Question: tt.question, Answer: "a"}, func(used qa.Usage) error {
			got = used
			return errFull
		})
		if !errors.Is(err, errFull) || got != tt.want {
			t.Errorf("usage of %q when setting %q = %+v, %v, want %+v", tt.owner, tt.question, got, err, tt.want)
		}
	}
}
