package httpretry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const requestBody = `{"model":"m","stream":true}`

type attempt struct {
	at   time.Time
	body string
}

type provider struct {
	attempts []attempt
	answer   func(n int) (*http.Response, error)
}

func (p *provider) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	p.attempts = append(p.attempts, attempt{at: time.Now(), body: string(body)})
	return p.answer(len(p.attempts))
}

func reply(status int, header http.Header, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
}

func send(t *testing.T, ctx context.Context, p *provider, final func(int, []byte) bool) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://provider.test/v1/messages", strings.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	return Do(&http.Client{Transport: p}, req, final)
}

func neverFinal(int, []byte) bool { return false }

func TestTooManyRequestsIsSentAgainAfterTheWaitTheServerAsksFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &provider{answer: func(n int) (*http.Response, error) {
			if n == 1 {
				return reply(http.StatusTooManyRequests, http.Header{"Retry-After": {"7"}}, `{"error":"rate limited"}`), nil
			}
			return reply(http.StatusOK, nil, "data: {}\n\n"), nil
		}}
		resp, err := send(t, t.Context(), p, neverFinal)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK || len(p.attempts) != 2 {
			t.Fatalf("status %d after %d attempts, want 200 after 2", resp.StatusCode, len(p.attempts))
		}
		if gap := p.attempts[1].at.Sub(p.attempts[0].at); gap != 7*time.Second {
			t.Fatalf("waited %s, want 7s", gap)
		}
		if p.attempts[1].body != requestBody {
			t.Fatalf("second request body = %q, want %q", p.attempts[1].body, requestBody)
		}
	})
}

func TestAResponseTheCallerCallsFinalIsNotSentAgainAndKeepsItsBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const spendLimit = `{"error":{"code":"insufficient_quota"}}`
		p := &provider{answer: func(int) (*http.Response, error) {
			return reply(http.StatusTooManyRequests, nil, spendLimit), nil
		}}
		final := func(status int, body []byte) bool {
			return status == http.StatusTooManyRequests && strings.Contains(string(body), "insufficient_quota")
		}
		resp, err := send(t, t.Context(), p, final)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.attempts) != 1 || resp.StatusCode != http.StatusTooManyRequests || string(body) != spendLimit {
			t.Fatalf("%d attempts, status %d, body %q, want 1 attempt and the 429 with its body", len(p.attempts), resp.StatusCode, body)
		}
	})
}

func TestWaitingToSendAgainStopsWhenTheContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(10*time.Second, cancel)
		p := &provider{answer: func(int) (*http.Response, error) {
			return reply(http.StatusServiceUnavailable, http.Header{"Retry-After": {"30"}}, "overloaded"), nil
		}}
		start := time.Now()
		_, err := send(t, ctx, p, neverFinal)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed != 10*time.Second || len(p.attempts) != 1 {
			t.Fatalf("returned after %s and %d attempts, want 10s and 1 attempt", elapsed, len(p.attempts))
		}
	})
}

func TestFailedConnectionsAndServerErrorsAreSentAgainAtMostTwiceWithShortWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &provider{answer: func(n int) (*http.Response, error) {
			if n == 1 {
				return nil, errors.New("connection reset by peer")
			}
			return reply(http.StatusInternalServerError, nil, "internal error"), nil
		}}
		resp, err := send(t, t.Context(), p, neverFinal)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusInternalServerError || len(p.attempts) != 3 {
			t.Fatalf("status %d after %d attempts, want 500 after 3", resp.StatusCode, len(p.attempts))
		}
		limits := []time.Duration{500 * time.Millisecond, time.Second}
		for i, limit := range limits {
			if gap := p.attempts[i+1].at.Sub(p.attempts[i].at); gap < limit*3/4 || gap > limit {
				t.Fatalf("wait %d was %s, want between %s and %s", i+1, gap, limit*3/4, limit)
			}
		}
	})
}
