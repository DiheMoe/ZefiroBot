package github

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

const key = "secret-key-0123456789"

func TestAnAnswerKeepsWhatIsAskedForWithoutTheAddressesAndRepeatedObjects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.String() != "/repos/a/b/pulls?x=1" || string(body) != `{"title":"t"}` || r.Header.Get("Authorization") != "Bearer "+key {
			t.Errorf("request = %s %s %s", r.Method, r.URL, body)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":12345678901234567890,"url":"https://api/x","html_url":"https://github.com/a/b/pull/1","merged_at":null,"user":{"login":"me","id":1},"base":{"ref":"main","repo":{"full_name":"a/b","owner":{"login":"a"}}},"labels":[{"name":"bug","url":"https://api/l"}],"_links":{}}`)
	}))
	defer server.Close()
	got, err := New(server.URL, "ZefiroBot/test").Call(t.Context(), key, http.MethodPost, "/repos/a/b/pulls?x=1", []byte(`{"title":"t"}`))
	want := `{"base":{"ref":"main","repo":"a/b"},"html_url":"https://github.com/a/b/pull/1","id":12345678901234567890,"labels":[{"name":"bug"}],"user":"me"}`
	if err != nil || string(got) != want {
		t.Fatalf("Call = %s, %v, want %s", got, err, want)
	}
}

func TestAPathCannotSendTheKeyToAnotherHost(t *testing.T) {
	c := New("https://code.example", "ZefiroBot/test")
	if _, err := c.Call(t.Context(), key, http.MethodGet, "@evil.example/", nil); !errors.Is(err, port.ErrRejected) {
		t.Fatalf("Call = %v, want ErrRejected", err)
	}
}
