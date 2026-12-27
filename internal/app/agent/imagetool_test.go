package agent

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	rules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	"github.com/DiheMoe/ZefiroBot/internal/plugin"
)

const fakeImageCost rules.MicroUSD = 34_000

type fakeImages struct {
	mu      sync.Mutex
	prompts []string
	used    []string
}

func googleProvider(id int64, key string) port.Provider {
	return port.Provider{ID: id, Name: fmt.Sprint("google", id), Protocol: rules.Google, BaseURL: fmt.Sprintf("https://google%d.example", id), APIKey: key}
}

func (f *fakeImages) Generate(_ context.Context, ep port.Endpoint, r port.ImageRequest) ([]byte, rules.MicroUSD, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, r.Prompt)
	f.used = append(f.used, fmt.Sprint(ep.BaseURL, " ", ep.APIKey, " ", r.Model))
	return []byte("图：" + r.Prompt), fakeImageCost, nil
}

type answerFunc func(ctx context.Context, a port.AgentReply) error

func (f answerFunc) Deliver(ctx context.Context, _ plugin.Workspace, _ string, a port.AgentReply, _ func()) error {
	return f(ctx, a)
}

func (f answerFunc) ShowTyping(context.Context, plugin.Workspace, string) func() { return func() {} }

func newDrawingService(m *fakeStore, llm *fakeLLM, images *fakeImages, store *imageStore, replies answerFunc) *Service {
	m.providers = append(m.providers[:1], googleProvider(2, "image-key"))
	m.drawers = map[rules.Protocol]port.ImageGenerator{rules.Google: images}
	m.settings.Image = port.ImageSetting{ProviderID: 2, Model: rules.GeminiNanoBanana21}
	deps := testDeps(m, llm, &switches{})
	deps.ImageStore, deps.Replies = store, replies
	return New(deps)
}

func draw(id, prompt string) rules.ToolUse {
	return use(id, rules.GenerateImageTool, `{"prompt":"`+prompt+`"}`)
}

func TestAnImageDrawnBeforeAnInterruptionIsSentWithTheAnswerAndNotDrawnAgain(t *testing.T) {
	for _, tt := range []struct {
		name       string
		beforeSend bool
	}{
		{"while the model was writing the answer", false},
		{"while the answer was being sent", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, images, store := newFakeStore(), &fakeImages{}, &imageStore{}
				shutdown, stopOld := context.WithCancel(t.Context())
				llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
					switch {
					case n == 0:
						return calls(draw("c1", "一只猫")), nil
					case n == 1 && !tt.beforeSend:
						stopOld()
						return port.LLMResponse{}, errHang
					case n == 2:
						return calls(draw("c2", "一只狗")), nil
					}
					return answer("画好了", 100), nil
				}}
				interrupted := func(ctx context.Context, _ port.AgentReply) error {
					stopOld()
					return ctx.Err()
				}
				var got []port.AgentReply
				sent := func(_ context.Context, a port.AgentReply) error {
					got = append(got, a)
					return nil
				}
				old := newDrawingService(m, llm, images, store, interrupted)
				submit(t, old, "画一只猫", "m1")
				old.Drain(shutdown, group)
				time.Sleep(leaseTTL + time.Second)

				newDrawingService(m, llm, images, store, sent).Drain(t.Context(), group)

				if want := imageKeyOf([]byte("图：一只猫")); len(got) != 1 || got[0].Image != want || !slices.Equal(images.prompts, []string{"一只猫"}) {
					t.Fatalf("sent %+v after drawing %q, want the answer once with the first image and no second drawing", got, images.prompts)
				}
			})
		})
	}
}

func TestOnePersonGetsOneImagePerAnswerAndTenPerDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, images := newFakeStore(), &fakeImages{}
		llm := &fakeLLM{respond: func(n int, _ port.LLMRequest) (port.LLMResponse, error) {
			if n%2 == 0 {
				return calls(draw("c1", "一只猫"), draw("c2", "一只狗")), nil
			}
			return answer("好的", 100), nil
		}}
		s := newDrawingService(m, llm, images, &imageStore{}, func(context.Context, port.AgentReply) error { return nil })
		for range dailyImages + 1 {
			submit(t, s, "画图", "m1")
			s.Drain(t.Context(), group)
		}
		drawn := len(images.prompts)

		submitAs(t, s, other, "画图", "m2")
		s.Drain(t.Context(), group)

		if drawn != dailyImages || len(images.prompts) != dailyImages+1 {
			t.Fatalf("drew %d images for one person in a day and %d for the next one, want %d and 1", drawn, len(images.prompts)-drawn, dailyImages)
		}
	})
}

func TestDrawingUsesTheDefaultModelUnlessAnotherIsNamedAndSendsEachProviderOnlyItsOwnKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, google, openai := newFakeStore(), &fakeImages{}, &fakeImages{}
		m.providers = append(m.providers, googleProvider(2, "AIza-first"), googleProvider(3, "AIza-default"),
			port.Provider{ID: 4, Name: "openai", Protocol: rules.OpenAI, BaseURL: "https://openai.example/v1", APIKey: "sk-image"})
		m.drawers = map[rules.Protocol]port.ImageGenerator{rules.Google: google, rules.OpenAI: openai}
		m.settings.Image = port.ImageSetting{ProviderID: 3, Model: rules.GeminiNanoBanana21}
		deps := testDeps(m, &fakeLLM{}, &switches{})
		deps.ImageStore = &imageStore{}
		s := New(deps)
		named := use("i2", rules.GenerateImageTool, `{"prompt":"一只狗","model":"gpt-image-2.5-sunburst"}`)

		toolTurn(t, m, s, member, []rules.ToolUse{draw("i1", "一只猫")})
		toolTurn(t, m, s, member, []rules.ToolUse{named})
		m.settings.Image = port.ImageSetting{}
		unnamed := toolTurn(t, m, s, member, []rules.ToolUse{draw("i3", "一只鸟")})[0][0]

		if want := []string{"https://google3.example AIza-default gemini-nano-banana-2.1"}; !slices.Equal(google.used, want) {
			t.Fatalf("Google was asked with %q, want %q", google.used, want)
		}
		if want := []string{"https://openai.example/v1 sk-image gpt-image-2.5-sunburst"}; !slices.Equal(openai.used, want) {
			t.Fatalf("OpenAI was asked with %q, want %q", openai.used, want)
		}
		if !unnamed.Error {
			t.Fatalf("drawing without a default or a named model answered %+v, want an error the model can correct", unnamed)
		}
	})
}
