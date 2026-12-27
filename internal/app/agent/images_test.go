package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

type imageStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (s *imageStore) Put(_ context.Context, key, _ string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = bytes.Clone(data)
	return nil
}

func (s *imageStore) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	if !ok {
		return nil, port.ErrNotFound
	}
	return bytes.Clone(data), nil
}

func (s *imageStore) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects = nil
}

type downloads map[string][]byte

func (d downloads) Download(_ context.Context, source string, _ int) ([]byte, error) {
	data, ok := d[source]
	if !ok {
		return nil, errors.New("没有这个附件")
	}
	return data, nil
}

type sameImage struct{}

func (sameImage) Fit(_ context.Context, data []byte, _ int) (port.FittedImage, error) {
	return port.FittedImage{Data: data, ContentType: "image/png", Width: 40, Height: 30}, nil
}

func pngOf(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for y := range 30 {
		for x := range 40 {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newImageService(m *fakeStore, llm *fakeLLM, store *imageStore, files downloads) *Service {
	d := testDeps(m, llm, &switches{})
	d.ImageStore, d.ImageFitter, d.Attachments = store, sameImage{}, files
	return New(d)
}

func ask(t *testing.T, s *Service, text, replyTo string, images ...rules.Image) {
	t.Helper()
	if err := s.Submit(t.Context(), group, member, rules.Message{Nickname: "小明", Text: text, Images: images, ReplyTo: replyTo}); err != nil {
		t.Fatal(err)
	}
	var d deliveries
	drain(t.Context(), s, group, d.deliver, d.alert, noTyping)
	if len(d.got) != 1 {
		t.Fatalf("deliveries = %q, want one answer", d.got)
	}
}

func imageParts(req port.LLMRequest) []rules.Part {
	var parts []rules.Part
	for _, msg := range req.Messages {
		for _, p := range msg.User {
			if p.Image != nil {
				parts = append(parts, p)
			}
		}
	}
	return parts
}

func strippedReplies(req port.LLMRequest) []bool {
	var stripped []bool
	for _, msg := range req.Messages {
		if msg.Reply != nil {
			stripped = append(stripped, msg.StripThinking)
		}
	}
	return stripped
}

func TestSwitchingToAModelThatCannotSeeImagesReplacesThemWithAPlaceholderAndDropsTheOldThinking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.catalog[catalogKey{rules.Anthropic, "model"}] = port.CatalogModel{ImageInput: rules.ImagesSupported}
		m.catalog[catalogKey{rules.Anthropic, "blind"}] = port.CatalogModel{ImageInput: rules.ImagesUnsupported}
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newImageService(m, llm, &imageStore{}, map[string][]byte{"src-a": pngOf(t, color.RGBA{200, 0, 0, 255})})

		ask(t, s, "看看这张图", "m1", rules.Image{DownloadURL: "src-a"})
		m.settings.Main.Model = "blind"
		time.Sleep(time.Minute)
		ask(t, s, "现在呢", "m2")

		blind := llm.requests[1]
		if len(imageParts(blind)) != 0 || !strings.Contains(blind.Messages[0].User[0].Text, "[图片，当前模型不能看图片") {
			t.Fatalf("request to the model that cannot see images = %+v, want the image as a placeholder", blind.Messages[0])
		}
		if got := strippedReplies(blind); !reflect.DeepEqual(got, []bool{true}) {
			t.Fatalf("StripThinking of the reply that saw the image = %v, want it stripped", got)
		}
	})
}

func TestImagesTheProviderRejectsAreReplacedByPlaceholdersAndTheTurnIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.catalog[catalogKey{rules.Anthropic, "model"}] = port.CatalogModel{ImageInput: rules.ImagesSupported}
		llm := &fakeLLM{respond: func(_ int, req port.LLMRequest) (port.LLMResponse, error) {
			if len(imageParts(req)) > 0 {
				return port.LLMResponse{}, fmt.Errorf("%w：状态码 400，type=invalid_request_error", port.ErrRejected)
			}
			return answer("看不到图，不过可以聊", 100), nil
		}}
		s := newImageService(m, llm, &imageStore{}, map[string][]byte{"src-a": pngOf(t, color.RGBA{200, 0, 0, 255})})

		ask(t, s, "看看这张图", "m1", rules.Image{DownloadURL: "src-a"})
		time.Sleep(time.Minute)
		ask(t, s, "那换个话题", "m2")

		if len(llm.requests) != 3 || len(imageParts(llm.requests[1])) != 0 || !strings.Contains(llm.requests[1].Messages[0].User[0].Text, "[图片，已经不再交给你了") {
			t.Fatalf("%d requests, want the rejected one retried once with the image as a placeholder and the next turn sent without it", len(llm.requests))
		}
	})
}

func TestAnErrorThatIsNotARejectionOfTheRequestLeavesTheImagesInPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.catalog[catalogKey{rules.Anthropic, "model"}] = port.CatalogModel{ImageInput: rules.ImagesSupported}
		llm := &fakeLLM{respond: func(i int, _ port.LLMRequest) (port.LLMResponse, error) {
			if i == 0 {
				return port.LLMResponse{}, errors.New("状态码 401，type=authentication_error")
			}
			return answer("看到了", 100), nil
		}}
		s := newImageService(m, llm, &imageStore{}, map[string][]byte{"src-a": pngOf(t, color.RGBA{200, 0, 0, 255})})

		ask(t, s, "看看这张图", "m1", rules.Image{DownloadURL: "src-a"})
		ask(t, s, "再看看", "m2")

		last := llm.requests[len(llm.requests)-1]
		if len(imageParts(last)) != 1 {
			t.Fatalf("%d requests, the last with %d images, want the image still sent after the key failure", len(llm.requests), len(imageParts(last)))
		}
	})
}

func TestTheImageLimitGoesFirstToTheQuestionsOwnAndQuotedImages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.catalog[catalogKey{rules.Anthropic, "model"}] = port.CatalogModel{ImageInput: rules.ImagesSupported}
		files := map[string][]byte{}
		for i, name := range []string{"recent-1", "recent-2", "own-1", "own-2", "own-3", "quoted"} {
			files[name] = pngOf(t, color.RGBA{uint8(40 * i), 0, 0, 255})
		}
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newImageService(m, llm, &imageStore{}, files)
		for _, name := range []string{"recent-1", "recent-2"} {
			if err := s.CollectChat(t.Context(), group, member, rules.Message{Images: []rules.Image{{DownloadURL: name}}}); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(5 * time.Second)

		question := rules.Message{
			Text:    "这些是什么",
			Images:  []rules.Image{{DownloadURL: "own-1"}, {DownloadURL: "own-2"}, {DownloadURL: "own-3"}},
			Quote:   &rules.Quote{Images: []rules.Image{{DownloadURL: "quoted"}}},
			ReplyTo: "m1",
		}
		if err := s.Submit(t.Context(), group, member, question); err != nil {
			t.Fatal(err)
		}
		var d deliveries
		drain(t.Context(), s, group, d.deliver, d.alert, noTyping)

		req := llm.requests[0]
		var shown [][]byte
		for _, p := range imageParts(req) {
			shown = append(shown, req.Images[p.Image.Key])
		}
		want := [][]byte{files["own-1"], files["own-2"], files["own-3"], files["quoted"]}
		if !slices.EqualFunc(sorted(shown), sorted(want), bytes.Equal) || strings.Count(lastUser(req), "最多交给你 4 张图片") != 2 {
			t.Fatalf("request shows %d images, want the question's own three and the quoted one, with the two images sent before it left out", len(shown))
		}
	})
}

func sorted(images [][]byte) [][]byte {
	images = slices.Clone(images)
	slices.SortFunc(images, bytes.Compare)
	return images
}

func TestTheThinkingOfTheFallbackModelIsNotSentBackToTheMainModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.providers = append(m.providers, port.Provider{ID: 2, Name: "spare", Protocol: rules.Anthropic, BaseURL: "https://spare.example", APIKey: "key-87654321"})
		m.settings.Fallback = port.ModelSetting{ProviderID: 2, Model: "spare-model"}
		llm := &fakeLLM{respond: func(n int, req port.LLMRequest) (port.LLMResponse, error) {
			if req.Model == "model" && n == 0 {
				return port.LLMResponse{}, fmt.Errorf("%w：状态码 529", port.ErrUnavailable)
			}
			return answer("好的", 100), nil
		}}
		s := newImageService(m, llm, &imageStore{}, nil)

		ask(t, s, "你好", "m1")
		time.Sleep(time.Minute)
		ask(t, s, "再说一次", "m2")

		last := llm.requests[len(llm.requests)-1]
		if got := strippedReplies(last); last.Model != "model" || !reflect.DeepEqual(got, []bool{true}) {
			t.Fatalf("last request went to %s with StripThinking %v, want the main model without the fallback's thinking", last.Model, got)
		}
	})
}

func TestAnImageThatCanNoLongerBeReadIsReplacedByAPlaceholderAndTheThinkingBeforeItIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.catalog[catalogKey{rules.Anthropic, "model"}] = port.CatalogModel{ImageInput: rules.ImagesSupported}
		store := &imageStore{}
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newImageService(m, llm, store, map[string][]byte{"src-a": pngOf(t, color.RGBA{200, 0, 0, 255})})

		ask(t, s, "看看这张图", "m1", rules.Image{DownloadURL: "src-a"})
		store.clear()
		time.Sleep(time.Minute)
		ask(t, s, "再看看", "m2")

		second := llm.requests[1]
		if len(imageParts(second)) != 0 || !strings.Contains(second.Messages[0].User[0].Text, "[图片，已经不再交给你了") {
			t.Fatalf("message with the lost image was sent as %+v, want a placeholder", second.Messages[0])
		}
		if got := strippedReplies(second); !reflect.DeepEqual(got, []bool{true}) {
			t.Fatalf("StripThinking of the reply that saw the image = %v, want it stripped", got)
		}
	})
}

func TestAnImageSentJustBeforeAQuestionGoesWithItButOldImagesAndOtherPeoplesImagesDoNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newFakeStore()
		m.catalog[catalogKey{rules.Anthropic, "model"}] = port.CatalogModel{ImageInput: rules.ImagesSupported}
		mine := pngOf(t, color.RGBA{0, 200, 0, 255})
		files := map[string][]byte{"src-old": pngOf(t, color.RGBA{0, 0, 200, 255}), "src-other": pngOf(t, color.RGBA{200, 200, 0, 255}), "src-mine": mine}
		llm := &fakeLLM{respond: func(int, port.LLMRequest) (port.LLMResponse, error) { return answer("好的", 100), nil }}
		s := newImageService(m, llm, &imageStore{}, files)
		chat := func(actor plugin.Actor, source string) {
			if err := s.CollectChat(t.Context(), group, actor, rules.Message{Images: []rules.Image{{DownloadURL: source}}}); err != nil {
				t.Fatal(err)
			}
		}

		chat(member, "src-old")
		time.Sleep(2 * time.Minute)
		chat(other, "src-other")
		chat(member, "src-mine")
		time.Sleep(5 * time.Second)
		ask(t, s, "这是什么", "m1")

		req := llm.requests[0]
		shown := imageParts(req)
		if len(shown) != 1 || !bytes.Equal(req.Images[shown[0].Image.Key], mine) {
			t.Fatalf("request shows %d images, want only the image the asker sent just before", len(shown))
		}
		if text := lastUser(req); strings.Count(text, "[图片]") != 2 {
			t.Fatalf("user message = %q, want the other two images as placeholders in the chat records", text)
		}
	})
}
