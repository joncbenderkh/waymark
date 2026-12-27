// SPDX-License-Identifier: GPL-3.0-only

package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/libdns/cloudflare"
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

// cloudflareAPI answers like Cloudflare for a zone with one proxied record and
// keeps the body of each write.
type cloudflareAPI struct {
	t      *testing.T
	writes []map[string]any
}

func (api *cloudflareAPI) Do(req *http.Request) (*http.Response, error) {
	const record = `{"id":"r1","type":"A","name":"host.example.com","content":"%s","proxied":true,"ttl":1}`
	if got := req.Header.Get("Authorization"); got != "Bearer secret" {
		api.t.Errorf("Authorization = %q", got)
	}
	var result string
	switch {
	case req.Method == http.MethodPatch:
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		api.writes = append(api.writes, body)
		result = fmt.Sprintf(record, body["content"])
	case req.Method != http.MethodGet:
		return nil, fmt.Errorf("unexpected %s %s", req.Method, req.URL)
	case strings.HasSuffix(req.URL.Path, "/zones"):
		result = `[{"id":"z1","name":"example.com"}]`
	default:
		result = "[" + fmt.Sprintf(record, "192.0.2.1") + "]"
	}
	body := `{"success":true,"result":` + result + `,"result_info":{"page":1,"per_page":100,"count":1,"total_count":1}}`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// The proxied flag is invisible through libdns, so waymark relies on the
// Cloudflare package leaving it out of updates.
func TestCloudflareUpdateLeavesProxiedAlone(t *testing.T) {
	p, err := New("cloudflare", func(name string) (string, error) {
		if name != "cloudflare-api-token" {
			t.Errorf("credential = %q", name)
		}
		return "secret", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	api := &cloudflareAPI{t: t}
	p.(*cloudflare.Provider).HTTPClient = api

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
