// SPDX-License-Identifier: GPL-3.0-only

// Package update makes DNS records match the host's current address.
package update

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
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
	Logger   *slog.Logger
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
			logger.Error("update failed", "error", err)
			failed++
		}
	}
	return failed
}

func (u *Updater) update(ctx context.Context, logger *slog.Logger, record config.Record) error {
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
	all, err := p.GetRecords(ctx, zone)
	if err != nil {
		return fmt.Errorf("read live records: %w", err)
	}
	live := matching(all, record)

	if check(live, record, addr) == nil {
		logger.Info("unchanged", "address", addr)
		return nil
	}

	want := libdns.Address{Name: record.Name, TTL: wantedTTL(live, record), IP: addr}
	logger = logger.With("from", describe(live), "to", describe([]libdns.RR{want.RR()}))
	if u.DryRun {
		logger.Info("would update")
		return nil
	}
	stored, err := p.SetRecords(ctx, zone, []libdns.Record{want})
	if err != nil {
		return fmt.Errorf("write record: %w", err)
	}
	if err := check(matching(stored, record), record, addr); err != nil {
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

// check says how the live records differ from what the config asks for.
func check(live []libdns.RR, record config.Record, addr netip.Addr) error {
	if len(live) != 1 {
		return fmt.Errorf("found %d records instead of 1", len(live))
	}
	if live[0].Data != addr.String() {
		return fmt.Errorf("address is %s instead of %s", live[0].Data, addr)
	}
	if record.TTL != nil && live[0].TTL != time.Duration(*record.TTL) {
		return fmt.Errorf("ttl is %s instead of %s; if the provider manages it, as Cloudflare does for proxied records, remove ttl from the config",
			live[0].TTL, time.Duration(*record.TTL))
	}
	return nil
}

// wantedTTL keeps the live TTL unless the config sets one. It is zero for a new
// record without a configured TTL, which leaves the choice to the provider.
func wantedTTL(live []libdns.RR, record config.Record) time.Duration {
	switch {
	case record.TTL != nil:
		return time.Duration(*record.TTL)
	case len(live) > 0:
		return live[0].TTL
	default:
		return 0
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
