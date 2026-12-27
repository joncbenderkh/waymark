// SPDX-License-Identifier: GPL-3.0-only

package update

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/libdns/libdns"

	"github.com/joncbenderkh/waymark/internal/config"
	"github.com/joncbenderkh/waymark/internal/provider"
)

// delegatedProvider reports its own name servers for the zone.
type delegatedProvider struct {
	*fakeProvider
	assigned []string
	err      error
}

func (p delegatedProvider) NameServers(context.Context, string) ([]string, error) {
	return p.assigned, p.err
}

func TestRunChecksWhoServesTheZone(t *testing.T) {
	broken := errors.New("broken")
	tests := []struct {
		name        string
		public      []string
		publicErr   error
		assigned    []string
		assignedErr error
		wantWrites  int
		wantFailed  int
		wantLog     string
	}{
		{name: "same name servers", public: []string{"NS2.example.net.", "NS1.example.net."}, assigned: nameServers, wantWrites: 1, wantLog: "msg=updated"},
		{name: "served elsewhere", public: []string{"ns1.example.org."}, assigned: nameServers, wantFailed: 1, wantLog: "public name servers are ns1.example.org, the provider's are ns1.example.net, ns2.example.net"},
		{name: "served by several providers", public: []string{"ns1.example.net.", "ns1.example.org."}, assigned: nameServers, wantWrites: 1, wantLog: "nameservers=ns1.example.org"},
		{name: "lookup fails", publicErr: broken, assigned: nameServers, wantWrites: 1, wantFailed: 1, wantLog: "look up the zone's name servers: broken"},
		{name: "provider does not answer", public: nameServers, assignedErr: broken, wantWrites: 1, wantFailed: 1, wantLog: "ask the provider for the zone's name servers: broken"},
		{name: "provider names none", public: nameServers, wantWrites: 1, wantFailed: 1, wantLog: "no name servers to compare"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeProvider{records: []libdns.RR{a("host", oldAddress, time.Hour)}}
			var log bytes.Buffer
			u := updater(f, &log)
			u.Provider = func(string) (provider.Provider, error) {
				return delegatedProvider{f, tt.assigned, tt.assignedErr}, nil
			}
			u.NameServers = func(_ context.Context, zone string) ([]string, error) {
				if zone != "example.com." {
					t.Errorf("zone = %q", zone)
				}
				return tt.public, tt.publicErr
			}
			if failed := u.Run(t.Context(), []config.Record{record("host", nil)}); failed != tt.wantFailed {
				t.Errorf("failed = %d, want %d", failed, tt.wantFailed)
			}
			if f.writes != tt.wantWrites {
				t.Errorf("writes = %d, want %d", f.writes, tt.wantWrites)
			}
			if !strings.Contains(log.String(), tt.wantLog) {
				t.Errorf("log = %s, want it to contain %q", &log, tt.wantLog)
			}
		})
	}
}

func TestRunFailsUnchangedRecordServedElsewhere(t *testing.T) {
	f := &fakeProvider{records: []libdns.RR{a("host", newAddress, time.Hour)}}
	u := updater(f, new(bytes.Buffer))
	u.NameServers = func(context.Context, string) ([]string, error) { return []string{"ns1.example.org"}, nil }
	if failed := u.Run(t.Context(), []config.Record{record("host", nil)}); failed != 1 {
		t.Errorf("failed = %d, want 1", failed)
	}
}

func TestDryRunFailsWhenServedElsewhere(t *testing.T) {
	f := &fakeProvider{records: []libdns.RR{a("host", oldAddress, time.Hour)}}
	var log bytes.Buffer
	u := updater(f, &log)
	u.DryRun = true
	u.NameServers = func(context.Context, string) ([]string, error) { return []string{"ns1.example.org"}, nil }
	if failed := u.Run(t.Context(), []config.Record{record("host", nil)}); failed != 1 {
		t.Errorf("failed = %d, want 1", failed)
	}
	if strings.Contains(log.String(), "would update") {
		t.Errorf("log = %s, want no planned update", &log)
	}
}

func TestRunUpdatesWhenTheLookupHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &ctxProvider{fakeProvider: &fakeProvider{}}
		u := updater(f.fakeProvider, new(bytes.Buffer))
		u.Provider = func(string) (provider.Provider, error) { return f, nil }
		u.NameServers = func(ctx context.Context, _ string) ([]string, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if failed := u.Run(t.Context(), []config.Record{record("host", nil)}); failed != 1 {
			t.Errorf("failed = %d, want 1", failed)
		}
		if f.writes != 1 {
			t.Errorf("writes = %d, want 1", f.writes)
		}
	})
}

// ctxProvider refuses to work once the time for the record is up.
type ctxProvider struct{ *fakeProvider }

func (p *ctxProvider) GetRecords(ctx context.Context, zone string) ([]libdns.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return p.fakeProvider.GetRecords(ctx, zone)
}
