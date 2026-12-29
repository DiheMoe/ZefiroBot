package webapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DiheMoe/ZefiroBot/internal/plugin"
	"github.com/DiheMoe/ZefiroBot/internal/plugin/steam"
)

type transport func(key string) (status int, retryAfter string)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) {
	status, retryAfter := f(r.Header.Get("x-webapi-key"))
	return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {retryAfter}}, Body: io.NopCloser(strings.NewReader(`{"response":{"players":[]}}`)), Request: r}, nil
}

type savedKeys []plugin.APIKey

func (k savedKeys) APIKeys(context.Context) ([]plugin.APIKey, error) { return slices.Clone(k), nil }

func (k savedKeys) SetRefused(_ context.Context, key plugin.APIKey) error {
	k[slices.IndexFunc(k, func(saved plugin.APIKey) bool { return saved.ID == key.ID })] = key
	return nil
}

func (k savedKeys) refused() (secrets []string) {
	for _, key := range k {
		if !key.RefusedAt.IsZero() {
			secrets = append(secrets, key.Secret)
		}
	}
	return secrets
}

func TestARefusedKeyRestsWhileTheOthersAreUsedUntilSteamTakesItAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := savedKeys{{ID: 1, Secret: "revoked"}, {ID: 2, Secret: "good"}}
		revoked := http.StatusForbidden
		var used []string
		c := New(keys, slog.New(slog.DiscardHandler))
		c.http.Transport = transport(func(key string) (int, string) {
			used = append(used, key)
			if key == "revoked" {
				return revoked, ""
			}
			return http.StatusOK, ""
		})
		ask := func(times int) []string {
			t.Helper()
			used = nil
			for range times {
				if _, err := c.Sightings(t.Context(), []int64{1}); err != nil {
					t.Fatal(err)
				}
			}
			return used
		}
		ask(2)
		if got := ask(2); slices.Contains(got, "revoked") || !slices.Equal(keys.refused(), []string{"revoked"}) {
			t.Fatalf("asked with %q and marked %q, want the revoked key marked and resting", got, keys.refused())
		}
		revoked = http.StatusOK
		time.Sleep(refusedRest)
		if got := ask(2); !slices.Contains(got, "revoked") || len(keys.refused()) > 0 {
			t.Fatalf("asked with %q and still marked %q after Steam took the key again", got, keys.refused())
		}
	})
}

func TestARateLimitIsRetriedAtOnceUnlessSteamSaysHowLongToWait(t *testing.T) {
	for name, tt := range map[string]struct {
		limits     int
		retryAfter string
		requests   int
		ok         bool
	}{
		"goes away":     {limits: 2, requests: 3, ok: true},
		"stays":         {limits: 100, requests: limitedTries},
		"says how long": {limits: 1, retryAfter: "60", requests: 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				c := New(savedKeys{{ID: 1, Secret: "key"}}, slog.New(slog.DiscardHandler))
				c.http.Transport = transport(func(string) (int, string) {
					requests++
					if requests <= tt.limits {
						return http.StatusTooManyRequests, tt.retryAfter
					}
					return http.StatusOK, ""
				})
				if _, err := c.Sightings(t.Context(), []int64{1}); (err == nil) != tt.ok || requests != tt.requests {
					t.Fatalf("Sightings = %v after %d requests, want success %v after %d", err, requests, tt.ok, tt.requests)
				}
			})
		})
	}
}

func TestNonSteamGamesHaveNoAppAndHiddenProfilesAreNotVisible(t *testing.T) {
	got, err := parseSummaries([]byte(`{"response":{"players":[
		{"steamid":"76561198000000001","communityvisibilitystate":3,"personaname":"a\nb","avatarhash":"aa","personastate":3,"gameid":"1245620","gameextrainfo":"ELDEN RING"},
		{"steamid":"76561198000000002","communityvisibilitystate":3,"personaname":"c","avatarhash":"cc","personastate":1,"gameid":"14034187023519219712","gameextrainfo":"any text"},
		{"steamid":"76561198000000003","communityvisibilitystate":1,"personaname":"d","avatarhash":"dd","personastate":0}]}}`))
	want := []steam.Sighting{
		{ID: 76561198000000001, Name: "ab", Avatar: "aa", Persona: steam.Away, Visible: true, AppID: 1245620, AppName: "ELDEN RING"},
		{ID: 76561198000000002, Name: "c", Avatar: "cc", Persona: steam.Online, Visible: true},
		{ID: 76561198000000003, Name: "d", Avatar: "dd"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("parseSummaries = %+v, %v, want %+v", got, err, want)
	}
}
