package sse

import (
	"reflect"
	"strings"
	"testing"
)

func collect(t *testing.T, stream string) []Event {
	t.Helper()
	var got []Event
	for ev, err := range Events(strings.NewReader(stream)) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ev)
	}
	return got
}

func TestStreamsAreSplitIntoEventsWithTheirTypeAndData(t *testing.T) {
	tests := []struct {
		name   string
		stream string
		want   []Event
	}{
		{
			name:   "data lines of one event are joined with newlines",
			stream: "event: delta\ndata: {\"text\":\ndata: \"a\"}\n\n",
			want:   []Event{{Type: "delta", Data: []byte("{\"text\":\n\"a\"}")}},
		},
		{
			name:   "comments and the id and retry fields are ignored",
			stream: ": keep-alive\n\nid: 7\nretry: 1000\nevent: ping\n: still thinking\ndata: {}\n\n",
			want:   []Event{{Type: "ping", Data: []byte("{}")}},
		},
		{
			name:   "CRLF line ends",
			stream: "data: {\"n\":1}\r\n\r\ndata: {\"n\":2}\r\n\r\n",
			want:   []Event{{Data: []byte(`{"n":1}`)}, {Data: []byte(`{"n":2}`)}},
		},
		{
			name:   "the last event needs no blank line",
			stream: "event: a\ndata: 1\n\nevent: b\ndata: 2",
			want:   []Event{{Type: "a", Data: []byte("1")}, {Type: "b", Data: []byte("2")}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := collect(t, tt.stream); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("events = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAnEventOfSeveralMegabytesIsReadWhole(t *testing.T) {
	data := strings.Repeat("x", 5<<20)
	got := collect(t, "event: response.completed\ndata: "+data+"\n\n")
	if len(got) != 1 || got[0].Type != "response.completed" || string(got[0].Data) != data {
		t.Fatalf("got %d events, want one event with %d bytes of data", len(got), len(data))
	}
}
