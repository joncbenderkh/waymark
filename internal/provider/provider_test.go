// SPDX-License-Identifier: GPL-3.0-only

package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/libdns/libdns"
)

func TestNewReportsUnknownProvider(t *testing.T) {
	_, err := New("nowhere", nil)
	if err == nil || !strings.Contains(err.Error(), "known: cloudflare") {
		t.Errorf("error = %v, want the known providers", err)
	}
}

func TestNewReportsMissingCredential(t *testing.T) {
	missing := errors.New("missing")
	_, err := New("cloudflare", func(string) (string, error) { return "", missing })
	if !errors.Is(err, missing) {
		t.Errorf("error = %v, want %v", err, missing)
	}
}

// cloudflareAPI answers like Cloudflare for a zone with the given proxied A
// records of host.example.com, plus a record libdns cannot parse, and keeps the
// body of each write.
type cloudflareAPI struct {
	t      *testing.T
	live   []string
	writes []map[string]any
}

func (api *cloudflareAPI) Do(req *http.Request) (*http.Response, error) {
	const record = `{"id":"r1","type":"A","name":"host.example.com","content":"%s","proxied":true,"ttl":1}`
	if got := req.Header.Get("Authorization"); got != "Bearer secret" {
		api.t.Errorf("Authorization = %q", got)
	}
	var result string
	switch {
	case req.Method == http.MethodPatch, req.Method == http.MethodPost:
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		api.writes = append(api.writes, body)
		result = fmt.Sprintf(record, body["content"])
	case req.Method != http.MethodGet:
		return nil, fmt.Errorf("unexpected %s %s", req.Method, req.URL)
	case strings.HasSuffix(req.URL.Path, "/zones"):
		if req.URL.Query().Has("type") {
			api.t.Errorf("zone lookup %s has a record type", req.URL)
		}
		if name := strings.TrimSuffix(req.URL.Query().Get("name"), "."); name != "example.com" {
			api.t.Errorf("zone lookup for %q", name)
		}
		result = `[{"id":"z1","name":"example.com","name_servers":["a.ns.example.net","b.ns.example.net"],"vanity_name_servers":["ns1.example.com"]}]`
	default:
		found := make([]string, len(api.live))
		for i, address := range api.live {
			found[i] = fmt.Sprintf(record, address)
		}
		if req.URL.Query().Get("type") != "A" {
			found = append(found, `{"id":"r2","type":"SVCB","name":"svc.example.com","content":"1 . alpn=h2","ttl":1}`)
		}
		result = "[" + strings.Join(found, ",") + "]"
	}
	body := `{"success":true,"result":` + result + `,"result_info":{"page":1,"per_page":100,"count":1,"total_count":1}}`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func newTestCloudflare(t *testing.T, live ...string) (Provider, *cloudflareAPI) {
	t.Helper()
	p, err := New("cloudflare", func(name string) (string, error) {
		if name != "cloudflare-api-token" {
			t.Errorf("credential = %q", name)
		}
		return "secret", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.(*cloudflareProvider).HTTPClient.(cloudflareClient); !ok {
		t.Error("the provider does not use cloudflareClient")
	}
	api := &cloudflareAPI{t: t, live: live}
	p.(*cloudflareProvider).HTTPClient = cloudflareClient{api}
	return p, api
}

// The proxied flag is invisible through libdns, so waymark relies on the
// Cloudflare package leaving it out of updates.
func TestCloudflareUpdateLeavesProxiedAlone(t *testing.T) {
	p, api := newTestCloudflare(t, "192.0.2.1")
	live, err := p.GetRecords(t.Context(), "example.com.")
	if err != nil {
		t.Fatal(err)
	}
	if want := (libdns.RR{Name: "host", Type: "A", TTL: time.Second, Data: "192.0.2.1"}); len(live) != 1 || live[0].RR() != want {
		t.Fatalf("live = %+v, want %+v", live, want)
	}

	update := libdns.Address{Name: "host", TTL: live[0].RR().TTL, IP: netip.MustParseAddr("192.0.2.2")}
	if _, err := p.SetRecords(t.Context(), "example.com.", []libdns.Record{update}); err != nil {
		t.Fatal(err)
	}
	if len(api.writes) != 1 {
		t.Fatalf("writes = %v, want one", api.writes)
	}
	write := api.writes[0]
	if _, ok := write["proxied"]; ok {
		t.Errorf("write %v sets proxied", write)
	}
	if write["content"] != "192.0.2.2" || write["ttl"] != 1.0 {
		t.Errorf("write = %v, want the new address and the live TTL", write)
	}
}

func TestCloudflareCreateLeavesDefaultsToCloudflare(t *testing.T) {
	p, api := newTestCloudflare(t)
	create := libdns.Address{Name: "@", IP: netip.MustParseAddr("192.0.2.2")}
	if _, err := p.SetRecords(t.Context(), "example.com.", []libdns.Record{create}); err != nil {
		t.Fatal(err)
	}
	if len(api.writes) != 1 {
		t.Fatalf("writes = %v, want one", api.writes)
	}
	write := api.writes[0]
	if write["name"] != "@" || write["content"] != "192.0.2.2" {
		t.Errorf("write = %v, want the address at the zone itself", write)
	}
	for _, key := range []string{"ttl", "proxied"} {
		if _, ok := write[key]; ok {
			t.Errorf("write %v sets %s", write, key)
		}
	}
}

func TestCloudflareRefusesToReplaceSeveralRecords(t *testing.T) {
	p, api := newTestCloudflare(t, "192.0.2.1", "192.0.2.3")
	update := libdns.Address{Name: "host", IP: netip.MustParseAddr("192.0.2.2")}
	if _, err := p.SetRecords(t.Context(), "example.com.", []libdns.Record{update}); err == nil {
		t.Error("no error")
	}
	if len(api.writes) != 0 {
		t.Errorf("writes = %v, want none", api.writes)
	}
}

type fixedResponse struct {
	status            int
	contentType, body string
}

func (f fixedResponse) Do(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: f.status,
		Status:     fmt.Sprintf("%d %s", f.status, http.StatusText(f.status)),
		Header:     http.Header{"Content-Type": {f.contentType}},
		Body:       io.NopCloser(strings.NewReader(f.body)),
	}, nil
}

func TestCloudflareReportsErrors(t *testing.T) {
	tests := []struct {
		name     string
		response fixedResponse
		want     string
	}{
		{"error page", fixedResponse{http.StatusBadGateway, "text/html", "<html>Bad gateway</html>"}, "502 Bad Gateway"},
		{"error page labelled as JSON", fixedResponse{http.StatusBadGateway, "application/json", "<html>Bad gateway</html>"}, "502 Bad Gateway"},
		{"empty error", fixedResponse{http.StatusBadGateway, "application/json", ""}, "502 Bad Gateway"},
		{"API error labelled as text", fixedResponse{http.StatusForbidden, "text/plain", `{"errors":[{"code":9109,"message":"Invalid access token"}]}`}, "Invalid access token"},
		{"API error", fixedResponse{http.StatusForbidden, "application/json; charset=utf-8", `{"errors":[{"code":9109,"message":"Invalid access token"}]}`}, "Invalid access token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, _ := newTestCloudflare(t)
			p.(*cloudflareProvider).HTTPClient = cloudflareClient{tt.response}
			_, err := p.GetRecords(t.Context(), "example.com.")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
			_, err = p.NameServers(t.Context(), "example.com.")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("NameServers: error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestCloudflareNameServers(t *testing.T) {
	p, _ := newTestCloudflare(t)
	got, err := p.NameServers(t.Context(), "example.com.")
	if want := []string{"a.ns.example.net", "b.ns.example.net", "ns1.example.com"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
}

func TestCloudflareNameServersReportsMissingZone(t *testing.T) {
	p, _ := newTestCloudflare(t)
	p.(*cloudflareProvider).HTTPClient = fixedResponse{http.StatusOK, "application/json", `{"success":true,"result":[]}`}
	if got, err := p.NameServers(t.Context(), "example.com."); err == nil {
		t.Errorf("got %v, want an error", got)
	}
}
