package apiclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestBodyReadsPostponeTheTimeoutAndSilenceStillCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := withIdleTimeout(context.Background(), 120*time.Second)
		defer stop()
		pr, pw := io.Pipe()
		go func() {
			for range 3 {
				select {
				case <-time.After(90 * time.Second):
				case <-ctx.Done():
					return
				}
				_, _ = pw.Write([]byte{'x'})
			}
		}()
		base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			go func() {
				<-r.Context().Done()
				_ = pw.CloseWithError(context.Cause(r.Context()))
			}()
			return &http.Response{StatusCode: http.StatusOK, Body: pr, Request: r}, nil
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://provider.test/stream", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := idleTransport{base: base}.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		read := 0
		buf := make([]byte, 8)
		for {
			n, err := resp.Body.Read(buf)
			read += n
			if err != nil {
				break
			}
		}
		if read != 3 {
			t.Fatalf("read %d bytes, want 3", read)
		}
		if cause := context.Cause(ctx); !errors.Is(cause, errIdle) {
			t.Fatalf("cause = %v, want errIdle", cause)
		}
	})
}
