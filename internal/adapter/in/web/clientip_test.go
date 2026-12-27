package web

import (
	"net/http/httptest"
	"testing"
)

func TestTheLoginCounterKeyIsTheAddressTheEntryProxyAppendedSoAClientCannotPickItsOwn(t *testing.T) {
	tests := []struct {
		name      string
		forwarded []string
		remote    string
		want      string
	}{
		{"the last of several headers wins", []string{"203.0.113.9", "198.51.100.7"}, "10.0.0.2:41000", "198.51.100.7"},
		{"the last item of a comma separated header wins", []string{"203.0.113.9, 192.0.2.1, 198.51.100.7"}, "10.0.0.2:41000", "198.51.100.7"},
		{"an unparsable last item falls back to the connection address", []string{"198.51.100.7, not-an-address"}, "192.0.2.4:5555", "192.0.2.4"},
		{"no header falls back to the connection address", nil, "192.0.2.4:5555", "192.0.2.4"},
		{"an IPv4-mapped IPv6 address counts as the IPv4 address", []string{"::ffff:198.51.100.7"}, "10.0.0.2:41000", "198.51.100.7"},
		{"an IPv6 address counts as its /64", []string{"2001:db8:1:2:aaaa:bbbb:cccc:dddd"}, "10.0.0.2:41000", "2001:db8:1:2::/64"},
		{"an IPv6 connection address counts as its /64", nil, "[2001:db8:1:2::9]:5555", "2001:db8:1:2::/64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/session", nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.forwarded {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := clientIP(r); got != tt.want {
				t.Fatalf("clientIP = %q, want %q", got, tt.want)
			}
		})
	}
}
