// SPDX-License-Identifier: GPL-3.0-only

// Package update makes DNS records match the host's current address.
package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"runtime/debug"
	"strings"
	"time"

	"github.com/libdns/libdns"

	"github.com/joncbenderkh/waymark/internal/config"
	"github.com/joncbenderkh/waymark/internal/provider"
)

// recordTimeout bounds the work on one record, so that a service that hangs
// does not keep the other records from being updated.
const recordTimeout = 30 * time.Second

// Updater updates records. It keeps no state between runs: the provider's
// answer is the only truth, so a failed update is tried again on the next run.
type Updater struct {
	Provider func(name string) (provider.Provider, error)
	Address  func(ctx context.Context, source config.Source) (netip.Addr, error)
	// NameServers returns the zone's public name servers.
	NameServers func(ctx context.Context, zone string) ([]string, error)
	Logger      *slog.Logger
	// DryRun logs the changes without making them.
	DryRun bool
}

// Run updates every record and returns how many failed. Failures are logged,
// and one does not stop the others.
func (u *Updater) Run(ctx context.Context, records []config.Record) int {
	failed := 0
	for _, record := range records {
		logger := u.Logger.With("record", libdns.AbsoluteName(record.Name, record.Zone), "type", record.Type)
		if err := u.update(ctx, logger, record); err != nil {
			logger.Error("record failed", "error", err)
			failed++
		}
	}
	return failed
}

func (u *Updater) update(ctx context.Context, logger *slog.Logger, record config.Record) (err error) {
	// A crash in a provider package must not stop the other records.
	defer func() {
		if crash := recover(); crash != nil {
			err = fmt.Errorf("crash: %v\n%s", crash, debug.Stack())
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()

	addr, err := u.Address(ctx, record.Source)
	if err != nil {
		return fmt.Errorf("find address: %w", err)
	}
	p, err := u.Provider(record.Provider)
	if err != nil {
		return err
	}

	zone := record.Zone + "."
	authorityErr := u.checkAuthority(ctx, logger, p, zone)
	if errors.Is(authorityErr, errServedElsewhere) {
		return authorityErr
	}
	// Without an answer the record is still updated, but the run fails: a check
	// that never works must not go unnoticed.
	return errors.Join(authorityErr, u.match(ctx, logger, p, zone, record, addr))
}

// match makes the record at the provider match the address.
func (u *Updater) match(ctx context.Context, logger *slog.Logger, p provider.Provider, zone string, record config.Record, addr netip.Addr) error {
	all, err := p.GetRecords(ctx, zone)
	if err != nil {
		return fmt.Errorf("read live records: %w", err)
	}
	live := matching(all, record)

	ttl, anyTTL := wantedTTL(live, record)
	want := libdns.Address{Name: record.Name, TTL: ttl, IP: addr}
	if check(live, want.RR(), anyTTL) == nil {
		logger.Info("unchanged", "address", addr)
		return nil
	}
	if len(live) > 1 {
		logger.Warn("several records have this name and type; the provider may refuse to replace them with one", "records", len(live))
	}

	logger = logger.With("from", describe(live), "to", describe([]libdns.RR{want.RR()}))
	if u.DryRun {
		logger.Info("would update")
		return nil
	}
	logger.Info("updating")
	stored, err := p.SetRecords(ctx, zone, []libdns.Record{want})
	if err != nil {
		return fmt.Errorf("write record: %w", err)
	}
	if err := check(matching(stored, record), want.RR(), anyTTL); err != nil {
		if record.TTL != nil {
			err = fmt.Errorf("%w; if only the ttl differs, the provider manages it, as Cloudflare does for proxied records: remove ttl from the config", err)
		}
		return fmt.Errorf("the provider did not store the record as asked: %w", err)
	}
	logger.Info("updated")
	return nil
}

// matching returns the records with the configured name and type.
func matching(records []libdns.Record, record config.Record) []libdns.RR {
	var found []libdns.RR
	for _, r := range records {
		if rr := r.RR(); rr.Type == record.Type && strings.EqualFold(rr.Name, record.Name) {
			found = append(found, rr)
		}
	}
	return found
}

// check says how the live records differ from the wanted one.
func check(live []libdns.RR, want libdns.RR, anyTTL bool) error {
	if len(live) != 1 {
		return fmt.Errorf("found %d records instead of 1", len(live))
	}
	if live[0].Data != want.Data {
		return fmt.Errorf("address is %s instead of %s", live[0].Data, want.Data)
	}
	if !anyTTL && live[0].TTL != want.TTL {
		return fmt.Errorf("ttl is %s instead of %s", live[0].TTL, want.TTL)
	}
	return nil
}

// wantedTTL keeps the live TTL unless the config sets one. For a new record
// without a configured TTL the choice is the provider's, so any will do.
func wantedTTL(live []libdns.RR, record config.Record) (ttl time.Duration, anyTTL bool) {
	switch {
	case record.TTL != nil:
		return time.Duration(*record.TTL), false
	case len(live) > 0:
		return live[0].TTL, false
	default:
		return 0, true
	}
}

func describe(records []libdns.RR) string {
	if len(records) == 0 {
		return "none"
	}
	parts := make([]string, len(records))
	for i, r := range records {
		ttl := "default"
		if r.TTL != 0 {
			ttl = r.TTL.String()
		}
		parts[i] = fmt.Sprintf("%s (ttl %s)", r.Data, ttl)
	}
	return strings.Join(parts, ", ")
}

// Once wraps a provider constructor so that records with the same provider
// share one instance, and with it the zone details it caches.
func Once(construct func(name string) (provider.Provider, error)) func(name string) (provider.Provider, error) {
	made := make(map[string]provider.Provider)
	return func(name string) (provider.Provider, error) {
		if p, ok := made[name]; ok {
			return p, nil
		}
		p, err := construct(name)
		if err != nil {
			return nil, err
		}
		made[name] = p
		return p, nil
	}
}
