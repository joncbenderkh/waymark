// SPDX-License-Identifier: GPL-3.0-only

package update

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/libdns/libdns"

	"github.com/joncbenderkh/waymark/internal/config"
	"github.com/joncbenderkh/waymark/internal/provider"
)

const (
	oldAddress = "192.0.2.1"
	newAddress = "192.0.2.2"
)

// fakeProvider is an in-memory zone that follows the libdns contract.
type fakeProvider struct {
	records  []libdns.RR
	writes   int
	getErr   error
	setErr   error
	fixedTTL time.Duration
}

var nameServers = []string{"ns1.example.net", "ns2.example.net"}

func (*fakeProvider) NameServers(context.Context, string) ([]string, error) {
	return nameServers, nil
}

func (f *fakeProvider) GetRecords(_ context.Context, zone string) ([]libdns.Record, error) {
	if zone != "example.com." {
		return nil, errors.New("unknown zone " + zone)
	}
	if f.getErr != nil {
		return nil, f.getErr
	}
	return asRecords(f.records), nil
}

func (f *fakeProvider) SetRecords(_ context.Context, _ string, records []libdns.Record) ([]libdns.Record, error) {
	f.writes++
	if f.setErr != nil {
		return nil, f.setErr
	}
	var stored []libdns.RR
	for _, r := range records {
		rr := r.RR()
		if f.fixedTTL != 0 {
			rr.TTL = f.fixedTTL
		}
		f.records = slices.DeleteFunc(f.records, func(old libdns.RR) bool {
			return old.Name == rr.Name && old.Type == rr.Type
		})
		stored = append(stored, rr)
	}
	f.records = append(f.records, stored...)
	return asRecords(stored), nil
}

func asRecords(rrs []libdns.RR) []libdns.Record {
	records := make([]libdns.Record, len(rrs))
	for i, rr := range rrs {
		records[i] = rr
	}
	return records
}

func a(name, address string, ttl time.Duration) libdns.RR {
	return libdns.RR{Name: name, Type: "A", Data: address, TTL: ttl}
}

func record(name string, ttl *config.TTL) config.Record {
	return config.Record{
		Name: name, Zone: "example.com", Type: config.TypeA, TTL: ttl, Provider: "fake",
		Source: config.Source{Kind: config.SourceInterface, Interface: "eth0"},
	}
}

func updater(f *fakeProvider, log *bytes.Buffer) *Updater {
	return &Updater{
		Provider: func(string) (provider.Provider, error) { return f, nil },
		Address: func(context.Context, config.Source) (netip.Addr, error) {
			return netip.MustParseAddr(newAddress), nil
		},
		NameServers: func(context.Context, string) ([]string, error) { return nameServers, nil },
		Logger:      slog.New(slog.NewTextHandler(log, nil)),
	}
}

func TestRun(t *testing.T) {
	fiveMinutes := new(config.TTL(5 * time.Minute))
	other := []libdns.RR{
		{Name: "host", Type: "TXT", Data: "keep", TTL: time.Hour},
		a("other", oldAddress, time.Hour),
	}
	tests := []struct {
		name       string
		live       []libdns.RR
		ttl        *config.TTL
		dryRun     bool
		fixedTTL   time.Duration
		want       []libdns.RR
		wantWrites int
		wantFailed int
		wantLog    string
	}{
		{name: "unchanged", live: []libdns.RR{a("host", newAddress, time.Hour)}, want: []libdns.RR{a("host", newAddress, time.Hour)}, wantLog: "unchanged"},
		{name: "unchanged with configured ttl", live: []libdns.RR{a("host", newAddress, 5*time.Minute)}, ttl: fiveMinutes, want: []libdns.RR{a("host", newAddress, 5*time.Minute)}, wantLog: "unchanged"},
		{name: "live name in another case", live: []libdns.RR{a("HOST", newAddress, time.Hour)}, want: []libdns.RR{a("HOST", newAddress, time.Hour)}, wantLog: "unchanged"},
		{name: "changed address keeps the ttl", live: []libdns.RR{a("host", oldAddress, time.Hour)}, want: []libdns.RR{a("host", newAddress, time.Hour)}, wantWrites: 1, wantLog: "msg=updated"},
		{name: "changed ttl", live: []libdns.RR{a("host", newAddress, time.Hour)}, ttl: fiveMinutes, want: []libdns.RR{a("host", newAddress, 5*time.Minute)}, wantWrites: 1, wantLog: "msg=updated"},
		{name: "missing record", want: []libdns.RR{a("host", newAddress, 0)}, wantWrites: 1, wantLog: "from=none"},
		{name: "several records become one", live: []libdns.RR{a("host", oldAddress, time.Hour), a("host", newAddress, time.Hour)}, want: []libdns.RR{a("host", newAddress, time.Hour)}, wantWrites: 1, wantLog: "msg=updated"},
		{name: "dry run warns about several records", live: []libdns.RR{a("host", oldAddress, time.Hour), a("host", newAddress, time.Hour)}, dryRun: true, want: []libdns.RR{a("host", oldAddress, time.Hour), a("host", newAddress, time.Hour)}, wantLog: "may refuse"},
		{name: "provider changes an unconfigured ttl", live: []libdns.RR{a("host", oldAddress, time.Hour)}, fixedTTL: time.Minute, want: []libdns.RR{a("host", newAddress, time.Minute)}, wantWrites: 1, wantFailed: 1, wantLog: "ttl is 1m0s instead of 1h0m0s"},
		{name: "provider changes a zero ttl", live: []libdns.RR{a("host", oldAddress, 0)}, fixedTTL: time.Minute, want: []libdns.RR{a("host", newAddress, time.Minute)}, wantWrites: 1, wantFailed: 1, wantLog: "ttl is 1m0s instead of 0s"},
		{name: "new record takes the provider's ttl", fixedTTL: time.Minute, want: []libdns.RR{a("host", newAddress, time.Minute)}, wantWrites: 1, wantLog: "msg=updated"},
		{name: "dry run", live: []libdns.RR{a("host", oldAddress, time.Hour)}, dryRun: true, want: []libdns.RR{a("host", oldAddress, time.Hour)}, wantLog: `msg="would update"`},
		{name: "provider keeps its own ttl", live: []libdns.RR{a("host", oldAddress, time.Second)}, ttl: fiveMinutes, fixedTTL: time.Second, want: []libdns.RR{a("host", newAddress, time.Second)}, wantWrites: 1, wantFailed: 1, wantLog: "remove ttl from the config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeProvider{records: slices.Concat(other, tt.live), fixedTTL: tt.fixedTTL}
			var log bytes.Buffer
			u := updater(f, &log)
			u.DryRun = tt.dryRun
			if failed := u.Run(t.Context(), []config.Record{record("host", tt.ttl)}); failed != tt.wantFailed {
				t.Errorf("failed = %d, want %d", failed, tt.wantFailed)
			}
			if want := slices.Concat(other, tt.want); !slices.Equal(f.records, want) {
				t.Errorf("records = %+v, want %+v", f.records, want)
			}
			if f.writes != tt.wantWrites {
				t.Errorf("writes = %d, want %d", f.writes, tt.wantWrites)
			}
			if !strings.Contains(log.String(), tt.wantLog) {
				t.Errorf("log = %s, want it to contain %q", &log, tt.wantLog)
			}
			if tt.wantWrites > 0 && !strings.Contains(log.String(), "msg=updating") {
				t.Errorf("log = %s, want the change even if it fails", &log)
			}
			if tt.ttl == nil && strings.Contains(log.String(), "remove ttl") {
				t.Errorf("log = %s, want no advice about a ttl that is not configured", &log)
			}
		})
	}
}

func TestRunRetriesAfterFailure(t *testing.T) {
	f := &fakeProvider{records: []libdns.RR{a("host", oldAddress, time.Hour)}, setErr: errors.New("server error")}
	u := updater(f, new(bytes.Buffer))
	records := []config.Record{record("host", nil)}
	if failed := u.Run(t.Context(), records); failed != 1 {
		t.Fatalf("first run: failed = %d, want 1", failed)
	}
	f.setErr = nil
	if failed := u.Run(t.Context(), records); failed != 0 {
		t.Fatalf("second run: failed = %d, want 0", failed)
	}
	if f.writes != 2 || f.records[0].Data != newAddress {
		t.Errorf("writes = %d, records = %+v; want a retry that succeeds", f.writes, f.records)
	}
}

func TestRunContinuesAfterFailure(t *testing.T) {
	f := &fakeProvider{}
	var log bytes.Buffer
	u := updater(f, &log)
	u.Provider = func(name string) (provider.Provider, error) {
		if name == "broken" {
			return nil, errors.New("no token")
		}
		return f, nil
	}
	broken := record("first", nil)
	broken.Provider = "broken"
	if failed := u.Run(t.Context(), []config.Record{broken, record("second", nil)}); failed != 1 {
		t.Errorf("failed = %d, want 1", failed)
	}
	if len(f.records) != 1 || f.records[0].Name != "second" {
		t.Errorf("records = %+v, want the second one", f.records)
	}
	if !strings.Contains(log.String(), "record=first.example.com") {
		t.Errorf("log = %s, want it to name the failed record", &log)
	}
}

type crashingProvider struct{ *fakeProvider }

func (crashingProvider) GetRecords(context.Context, string) ([]libdns.Record, error) {
	panic("divide by zero")
}

func TestRunContinuesAfterCrash(t *testing.T) {
	f := &fakeProvider{}
	var log bytes.Buffer
	u := updater(f, &log)
	u.Provider = func(name string) (provider.Provider, error) {
		if name == "crashing" {
			return crashingProvider{f}, nil
		}
		return f, nil
	}
	crashing := record("first", nil)
	crashing.Provider = "crashing"
	if failed := u.Run(t.Context(), []config.Record{crashing, record("second", nil)}); failed != 1 {
		t.Errorf("failed = %d, want 1", failed)
	}
	if f.writes != 1 {
		t.Errorf("writes = %d, want the second record written", f.writes)
	}
	if !strings.Contains(log.String(), "crash: divide by zero") || !strings.Contains(log.String(), "update_test.go") {
		t.Errorf("log = %s, want the crash and its stack", &log)
	}
}

func TestRunLimitsTheTimePerRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeProvider{}
		u := updater(f, new(bytes.Buffer))
		find := u.Address
		u.Address = func(ctx context.Context, source config.Source) (netip.Addr, error) {
			if source.Interface == "hangs" {
				<-ctx.Done()
				return netip.Addr{}, ctx.Err()
			}
			time.Sleep(recordTimeout / 2)
			if err := ctx.Err(); err != nil {
				return netip.Addr{}, err
			}
			return find(ctx, source)
		}
		hanging := record("first", nil)
		hanging.Source.Interface = "hangs"
		if failed := u.Run(t.Context(), []config.Record{hanging, record("second", nil)}); failed != 1 {
			t.Errorf("failed = %d, want 1", failed)
		}
		if f.writes != 1 {
			t.Errorf("writes = %d, want the second record written", f.writes)
		}
	})
}

func TestRunLeavesRecordsAloneWithoutKnowingBoth(t *testing.T) {
	broken := errors.New("broken")
	for name, breakIt := range map[string]func(*Updater, *fakeProvider){
		"no valid address": func(u *Updater, _ *fakeProvider) {
			u.Address = func(context.Context, config.Source) (netip.Addr, error) { return netip.Addr{}, broken }
		},
		"live records unreadable": func(_ *Updater, f *fakeProvider) { f.getErr = broken },
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeProvider{records: []libdns.RR{a("host", oldAddress, time.Hour)}}
			u := updater(f, new(bytes.Buffer))
			breakIt(u, f)
			if failed := u.Run(t.Context(), []config.Record{record("host", nil)}); failed != 1 {
				t.Errorf("failed = %d, want 1", failed)
			}
			if f.writes != 0 {
				t.Errorf("writes = %d, want 0", f.writes)
			}
		})
	}
}

func TestOnce(t *testing.T) {
	calls := 0
	get := Once(func(string) (provider.Provider, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("broken")
		}
		return &fakeProvider{}, nil
	})
	if _, err := get("fake"); err == nil {
		t.Error("the first error is lost")
	}
	first, _ := get("fake")
	second, _ := get("fake")
	if first == nil || first != second || calls != 2 {
		t.Errorf("got %v and %v after %d calls, want one shared provider", first, second, calls)
	}
}
