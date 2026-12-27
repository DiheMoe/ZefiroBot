package mainapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/runner"
	api "github.com/DiheMoe/ZefiroBot/protocol/runner"
)

const token = "0123456789abcdef0123456789abcdef"

type request struct {
	line          string
	authorization string
	body          string
}

type recorder struct {
	mu       sync.Mutex
	requests []request
}

func (r *recorder) record(req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, request{line: req.Method + " " + req.URL.RequestURI(), authorization: req.Header.Get("Authorization"), body: string(body)})
}

func calls(c *Client) map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"register": func(ctx context.Context) error {
			return c.Register(ctx, "dev-machine", api.RegisterRequest{Version: "1", Repos: []string{"ZefiroBot"}})
		},
		"claim": func(ctx context.Context) error {
			_, err := c.Claim(ctx, api.LeaseRequest{ID: "LEASE0123456789ABCDEF", Runner: "dev-machine", Version: "1"})
			return err
		},
		"renew": func(ctx context.Context) error { _, err := c.Renew(ctx, "LEASE0123456789ABCDEF"); return err },
		"report": func(ctx context.Context) error {
			return c.Report(ctx, 7, []api.Event{{Type: api.EventSaid, Text: "在跑测试"}})
		},
		"ask":    func(ctx context.Context) error { return c.Ask(ctx, 7, "[需要决定]\n删不删？") },
		"answer": func(ctx context.Context) error { return c.Answer(ctx, 7, 3, "好的") },
		"finish": func(ctx context.Context) error {
			return c.Finish(ctx, 7, api.ResultRequest{Status: api.StatusSucceeded, Report: "做完了"})
		},
	}
}

func TestEveryCallGoesToThePathOfTheContractWithTheToken(t *testing.T) {
	rec := &recorder{}
	replies := map[string]string{
		"POST /api/runner/v1/leases":                      `{"id":"LEASE0123456789ABCDEF","ttl_seconds":60,"task":{"id":7,"kind":"develop","target":"ZefiroBot","base":"","text":"加一个命令","added_later":true},"added_later":1}`,
		"PUT /api/runner/v1/leases/LEASE0123456789ABCDEF": `{"cancel_requested":true,"messages":[{"id":3,"text":"先别动迁移","urgent":true,"source":"relay","added_later":true}]}`,
		"POST /api/runner/v1/tasks/7/questions":           `{"id":4}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		reply, ok := replies[r.Method+" "+r.URL.RequestURI()]
		switch {
		case !ok:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, reply)
		default:
			_, _ = io.WriteString(w, reply)
		}
	}))
	defer server.Close()
	c := New(server.URL, token, "zefiro-runner/test")
	ctx := t.Context()

	if err := c.Register(ctx, "dev-machine", api.RegisterRequest{Version: "1", Repos: []string{"ZefiroBot"}}); err != nil {
		t.Fatal(err)
	}
	task, err := c.Claim(ctx, api.LeaseRequest{ID: "LEASE0123456789ABCDEF", Runner: "dev-machine", Version: "1", Repos: []string{"ZefiroBot"}})
	if err != nil || task == nil || *task != (api.Task{ID: 7, Kind: api.KindDevelop, Target: "ZefiroBot", Text: "加一个命令"}) {
		t.Fatalf("Claim = %+v, %v, want task 7 with the fields this runner does not know ignored", task, err)
	}
	renewed := api.Renewal{CancelRequested: true, Messages: []api.Message{{ID: 3, Text: "先别动迁移", Urgent: true, Source: api.SourceRelay}}}
	if renewal, err := c.Renew(ctx, "LEASE0123456789ABCDEF"); err != nil || !reflect.DeepEqual(renewal, renewed) {
		t.Fatalf("Renew = %+v, %v", renewal, err)
	}
	if err := c.Report(ctx, 7, []api.Event{{Type: api.EventSaid, Text: "在跑测试"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Ask(ctx, 7, "[需要决定]\n删不删？"); err != nil {
		t.Fatal(err)
	}
	if err := c.Answer(ctx, 7, 3, "好的"); err != nil {
		t.Fatal(err)
	}
	if err := c.Finish(ctx, 7, api.ResultRequest{Status: api.StatusSucceeded, Branch: "task/7", Report: "做完了"}); err != nil {
		t.Fatal(err)
	}

	want := []request{
		{line: "PUT /api/runner/v1/runners/dev-machine", body: `{"version":"1","repos":["ZefiroBot"]}`},
		{line: "POST /api/runner/v1/leases", body: `{"id":"LEASE0123456789ABCDEF","runner":"dev-machine","version":"1","repos":["ZefiroBot"]}`},
		{line: "PUT /api/runner/v1/leases/LEASE0123456789ABCDEF"},
		{line: "POST /api/runner/v1/tasks/7/events", body: `{"events":[{"type":"said","text":"在跑测试"}]}`},
		{line: "POST /api/runner/v1/tasks/7/questions", body: `{"text":"[需要决定]\n删不删？"}`},
		{line: "PUT /api/runner/v1/tasks/7/messages/3/answer", body: `{"text":"好的"}`},
		{line: "PUT /api/runner/v1/tasks/7/result", body: `{"status":"succeeded","branch":"task/7","report":"做完了"}`},
	}
	for i := range want {
		want[i].authorization = "Bearer " + token
	}
	if !reflect.DeepEqual(rec.requests, want) {
		t.Fatalf("requests = %+v\nwant %+v", rec.requests, want)
	}
}

func TestStatusCodesBecomeTheErrorsTheRunnerActsOnWhateverTheBodyIs(t *testing.T) {
	var status int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "<html>Bad Gateway</html>")
	}))
	defer server.Close()
	c := New(server.URL, token, "zefiro-runner/test")
	sentinels := []error{runner.ErrGone, runner.ErrConflict, runner.ErrRefused}
	tests := []struct {
		status int
		want   error
	}{
		{http.StatusGone, runner.ErrGone},
		{http.StatusConflict, runner.ErrConflict},
		{http.StatusBadRequest, runner.ErrRefused},
		{http.StatusRequestEntityTooLarge, runner.ErrRefused},
		{http.StatusUnauthorized, nil},
		{http.StatusNotFound, nil},
		{http.StatusBadGateway, nil},
		{http.StatusFound, nil},
	}
	for _, tt := range tests {
		status = tt.status
		for name, call := range calls(c) {
			err := call(t.Context())
			if err == nil {
				t.Errorf("%s with status %d returned no error", name, tt.status)
				continue
			}
			for _, sentinel := range sentinels {
				if errors.Is(err, sentinel) != (sentinel == tt.want) {
					t.Errorf("%s with status %d = %v, want it to be %v only", name, tt.status, err, tt.want)
				}
			}
		}
	}

	status = http.StatusNoContent
	if task, err := c.Claim(t.Context(), api.LeaseRequest{ID: "LEASE0123456789ABCDEF", Runner: "dev-machine"}); err != nil || task != nil {
		t.Fatalf("Claim with 204 = %+v, %v, want no task and no error", task, err)
	}
	status = http.StatusCreated
	if task, err := c.Claim(t.Context(), api.LeaseRequest{ID: "LEASE0123456789ABCDEF", Runner: "dev-machine"}); err == nil {
		t.Fatalf("Claim with 201 and a body that is not a lease = %+v, want an error so that the claim is repeated", task)
	}
}

func TestATaskKindOrMessageSourceThisRunnerDoesNotKnowIsAnErrorAndNeverTakenForAKnownOne(t *testing.T) {
	reply := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
		}
		_, _ = io.WriteString(w, reply)
	}))
	defer server.Close()
	c := New(server.URL, token, "zefiro-runner/test")

	for _, kind := range []string{"review", ""} {
		reply = `{"task":{"id":7,"kind":"` + kind + `","target":"ZefiroBot","base":"","text":"看看这个分支"}}`
		task, err := c.Claim(t.Context(), api.LeaseRequest{ID: "LEASE0123456789ABCDEF", Runner: "dev-machine"})
		if !errors.Is(err, runner.ErrUnsupported) || task == nil || task.ID != 7 {
			t.Errorf("Claim of a task of kind %q = %+v, %v, want the task together with ErrUnsupported so that it can be reported as failed", kind, task, err)
		}
	}

	reply = `{"cancel_requested":true,"messages":[{"id":3,"text":"先别动迁移","source":"relay"},{"id":4,"text":"删掉旧表","source":"guest"},{"id":5,"text":"再删一个"}]}`
	want := api.Renewal{CancelRequested: true, Messages: []api.Message{{ID: 3, Text: "先别动迁移", Source: api.SourceRelay}}}
	if renewal, err := c.Renew(t.Context(), "LEASE0123456789ABCDEF"); !errors.Is(err, runner.ErrUnsupported) || !reflect.DeepEqual(renewal, want) {
		t.Errorf("Renew = %+v, %v, want ErrUnsupported with only the message whose source is known", renewal, err)
	}
}

func TestRedirectsAreNotFollowedSoTheTokenGoesNowhereElse(t *testing.T) {
	elsewhere := &recorder{}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.record(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	c := New(server.URL, token, "zefiro-runner/test")

	for name, call := range calls(c) {
		if err := call(t.Context()); err == nil {
			t.Errorf("%s answered with a redirect returned no error", name)
		}
	}
	if len(elsewhere.requests) != 0 {
		t.Fatalf("the other address received %+v, want the redirects not followed", elsewhere.requests)
	}
}

func TestAnAnswerOrResultTooLargeForARequestIsCutShortBeforeItIsSent(t *testing.T) {
	rec := &recorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	c := New(server.URL, token, "zefiro-runner/test")
	long := strings.Repeat("回答里有 <html> & \"引号\"\n", 200000)

	if err := c.Answer(t.Context(), 7, 3, long); err != nil {
		t.Fatal(err)
	}
	if err := c.Finish(t.Context(), 7, api.ResultRequest{Status: api.StatusSucceeded, Branch: "task/7", Report: long, Turns: 9}); err != nil {
		t.Fatal(err)
	}

	var answer api.AnswerRequest
	if body := rec.requests[0].body; len(body) > api.MaxBody || len(body) < api.MaxBody-8 || json.Unmarshal([]byte(body), &answer) != nil || !strings.HasPrefix(long, answer.Text) || answer.Text == "" {
		t.Fatalf("answer body is %d bytes, want valid JSON just under %d bytes holding the start of the text", len(body), api.MaxBody)
	}
	var result api.ResultRequest
	if body := rec.requests[1].body; len(body) > api.MaxResultBody || len(body) < api.MaxResultBody-8 || json.Unmarshal([]byte(body), &result) != nil || !strings.HasPrefix(long, result.Report) || result.Branch != "task/7" || result.Turns != 9 {
		t.Fatalf("result body is %d bytes, want valid JSON just under %d bytes with the other fields kept", len(body), api.MaxResultBody)
	}
}
