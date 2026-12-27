// SPDX-License-Identifier: GPL-3.0-only

package address

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/joncbenderkh/waymark/internal/config"
)

func TestFirstUsable(t *testing.T) {
	tests := []struct {
		name  string
		addrs []string
		want  string
	}{
		{"private address", []string{"192.168.1.20/24"}, "192.168.1.20"},
		{"skips loopback, link-local and IPv6", []string{"127.0.0.1/8", "169.254.3.4/16", "2001:db8::1/64", "192.0.2.7/24"}, "192.0.2.7"},
		{"first of several", []string{"192.0.2.7/24", "192.0.2.8/24"}, "192.0.2.7"},
		{"nothing usable", []string{"127.0.0.1/8", "fe80::1/64"}, ""},
		{"no addresses", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var addrs []net.Addr
			for _, cidr := range tt.addrs {
				ip, network, err := net.ParseCIDR(cidr)
				if err != nil {
					t.Fatal(err)
				}
				addrs = append(addrs, &net.IPNet{IP: ip, Mask: network.Mask})
			}
			got, err := firstUsable(addrs)
			if tt.want == "" {
				if err == nil {
					t.Errorf("got %s, want an error", got)
				}
				return
			}
			if err != nil || got.String() != tt.want {
				t.Errorf("got %s, %v; want %s", got, err, tt.want)
			}
		})
	}
}

func TestLookupReportsMissingInterface(t *testing.T) {
	_, err := Lookup(t.Context(), config.Source{Kind: config.SourceInterface, Interface: "waymark-none"})
	if err == nil || !strings.Contains(err.Error(), "waymark-none") {
		t.Errorf("error = %v, want the interface name", err)
	}
}

func TestFromPublic(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"address", http.StatusOK, "192.0.2.7\n", "192.0.2.7"},
		{"server error", http.StatusBadGateway, "192.0.2.7", ""},
		{"not an address", http.StatusOK, "<html>sign in</html>", ""},
		{"private address", http.StatusOK, "10.0.0.1", ""},
		{"IPv6 address", http.StatusOK, "2001:db8::1", ""},
		{"empty answer", http.StatusOK, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()
			got, err := fromPublic(t.Context(), publicClient(), server.URL)
			if tt.want == "" {
				if err == nil {
					t.Errorf("got %s, want an error", got)
				}
				return
			}
			if err != nil || got.String() != tt.want {
				t.Errorf("got %s, %v; want %s", got, err, tt.want)
			}
		})
	}
}
