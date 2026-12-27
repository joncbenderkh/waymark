// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libdns/libdns"

	"github.com/joncbenderkh/waymark/internal/config"
	"github.com/joncbenderkh/waymark/internal/provider"
	"github.com/joncbenderkh/waymark/internal/update"
)

func TestRun(t *testing.T) {
	// The address lookup fails, so nothing reaches a provider.
	failing := writeConfig(t)
	updater := update.Updater{Address: func(context.Context, config.Source) (netip.Addr, error) {
		return netip.Addr{}, errors.New("no address")
	}}

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"version", []string{"--version"}, exitOK, version + "\n", ""},
		{"help", []string{"--help"}, exitOK, "", "-config"},
		{"unknown flag", []string{"--nope"}, exitUsage, "", "-nope"},
		{"extra argument", []string{"extra"}, exitUsage, "", "unexpected argument"},
		{"missing config", []string{"--config", filepath.Join(t.TempDir(), "none.toml")}, exitFailure, "", "load config"},
		{"failed record", []string{"--config", failing}, exitFailure, "", "failed=1"},
		{"failed record in a dry run", []string{"--dry-run", "--config", failing}, exitFailure, "", "failed=1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(t.Context(), updater, tt.args, &stdout, &stderr); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.wantCode, &stderr)
			}
			if stdout.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func writeConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`
[[records]]
name = "host"
zone = "example.com"
type = "A"
provider = "fake"
source = { kind = "public" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// countingProvider has an empty zone and counts the writes to it.
type countingProvider struct{ writes int }

func (*countingProvider) NameServers(context.Context, string) ([]string, error) {
	return []string{"ns1.example.net"}, nil
}

func (*countingProvider) GetRecords(context.Context, string) ([]libdns.Record, error) {
	return nil, nil
}

func (p *countingProvider) SetRecords(_ context.Context, _ string, records []libdns.Record) ([]libdns.Record, error) {
	p.writes++
	return records, nil
}

func TestRunWritesOnlyWithoutDryRun(t *testing.T) {
	path := writeConfig(t)
	for _, tt := range []struct {
		args       []string
		wantWrites int
	}{
		{[]string{"--config", path}, 1},
		{[]string{"--dry-run", "--config", path}, 0},
	} {
		p := &countingProvider{}
		updater := update.Updater{
			Provider: func(string) (provider.Provider, error) { return p, nil },
			Address: func(context.Context, config.Source) (netip.Addr, error) {
				return netip.MustParseAddr("192.0.2.1"), nil
			},
			NameServers: p.NameServers,
		}
		var stderr bytes.Buffer
		if code := run(t.Context(), updater, tt.args, &stderr, &stderr); code != exitOK {
			t.Errorf("%v: exit code = %d; stderr: %s", tt.args, code, &stderr)
		}
		if p.writes != tt.wantWrites {
			t.Errorf("%v: writes = %d, want %d", tt.args, p.writes, tt.wantWrites)
		}
	}
}
