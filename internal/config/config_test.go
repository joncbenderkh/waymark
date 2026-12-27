// SPDX-License-Identifier: GPL-3.0-only

package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const validRecord = `
[[records]]
name = "host"
zone = "example.com"
type = "A"
ttl = "5m"
provider = "cloudflare"
source = { kind = "interface", interface = "eth0" }
`

func load(t *testing.T, content string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoadExample(t *testing.T) {
	cfg, err := Load("../../config.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	want := []Record{{
		Name:     "host",
		Zone:     "example.com",
		Type:     TypeA,
		TTL:      new(TTL(5 * time.Minute)),
		Provider: "cloudflare",
		Source:   Source{Kind: SourceInterface, Interface: "eth0"},
	}}
	if !reflect.DeepEqual(cfg.Records, want) {
		t.Errorf("records = %+v, want %+v", cfg.Records, want)
	}
}

func TestLoadNormalizesAndAllowsMissingTTL(t *testing.T) {
	cfg, err := load(t, `
[[records]]
name = "@"
zone = "Example.com."
type = "a"
provider = "cloudflare"
source = { kind = "public" }
`)
	if err != nil {
		t.Fatal(err)
	}
	want := Record{Name: "@", Zone: "example.com", Type: TypeA, Provider: "cloudflare", Source: Source{Kind: SourcePublic}}
	if cfg.Records[0] != want {
		t.Errorf("record = %+v, want %+v", cfg.Records[0], want)
	}
}

func TestLoadRejects(t *testing.T) {
	replace := func(old, replacement string) string {
		if !strings.Contains(validRecord, old) {
			t.Fatalf("%q is not in the valid record", old)
		}
		return strings.Replace(validRecord, old, replacement, 1)
	}
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{"empty file", "", "no records configured"},
		{"malformed file", "[[records", "read "},
		{"unknown key", validRecord + `token = "x"`, "unknown keys: records.token"},
		{"missing name", replace(`name = "host"`, ""), "name is required"},
		{"missing zone", replace(`zone = "example.com"`, ""), "zone is required"},
		{"missing type", replace(`type = "A"`, ""), "type is required"},
		{"missing provider", replace(`provider = "cloudflare"`, ""), "provider is required"},
		{"full name", replace(`"host"`, `"host.example.com"`), "relative to the zone"},
		{"zone as name", replace(`"host"`, `"example.com"`), "relative to the zone"},
		{"trailing dot", replace(`"host"`, `"host."`), "relative to the zone"},
		{"unsupported type", replace(`"A"`, `"AAAA"`), "not supported"},
		{"negative ttl", replace(`"5m"`, `"-5m"`), "whole seconds"},
		{"fractional ttl", replace(`"5m"`, `"1500ms"`), "whole seconds"},
		{"integer ttl", replace(`"5m"`, "300"), `must be a string such as "5m"`},
		{"large integer ttl", replace(`"5m"`, "3600000000000"), `must be a string such as "5m"`},
		{"malformed ttl", replace(`"5m"`, `"soon"`), "invalid duration"},
		{"zero ttl", replace(`"5m"`, `"0s"`), "whole seconds"},
		{"ttl above the DNS limit", replace(`"5m"`, `"2147483648s"`), "whole seconds"},
		{"key in another case", replace(`name = "host"`, "name = \"host\"\nName = \"other\""), "unknown keys: records.Name"},
		{"space in name", replace(`"host"`, `"my host"`), "may hold only"},
		{"empty label in name", replace(`"host"`, `"a..b"`), "empty label"},
		{"misplaced wildcard", replace(`"host"`, `"a.*"`), "may hold only"},
		{"empty label in zone", replace(`"example.com"`, `"example.com.."`), "empty label"},
		{"space in zone", replace(`"example.com"`, `"my example.com"`), "may hold only"},
		{"leading hyphen", replace(`"host"`, `"-host"`), "starts or ends with a hyphen"},
		{"trailing hyphen in zone", replace(`"example.com"`, `"example-.com"`), "starts or ends with a hyphen"},
		{"long label", replace(`"host"`, `"`+strings.Repeat("a", 64)+`"`), "longer than 63"},
		{"long domain", replace(`"host"`, `"`+strings.Repeat("a.", 122)+`a"`), "longer than 253"},
		{"spaces around name", replace(`"host"`, `"host "`), "surrounding spaces"},
		{"spaces around provider", replace(`"cloudflare"`, `" cloudflare"`), "surrounding spaces"},
		{"spaces around interface", replace(`"eth0"`, `"eth0 "`), "surrounding spaces"},
		{"Kelvin sign in name", replace(`"host"`, "\"\u212Aube\""), "may hold only"},
		{"long s in key", replace("source =", "\"\u017Fource\" = { kind = \"public\" }\nsource ="), "unknown keys: records."},
		{"blank provider", replace(`"cloudflare"`, `" "`), "provider is required"},
		{"blank interface", replace(`"eth0"`, `" "`), "source.interface is required"},
		{"record number on every error", replace(`"A"`, `"MX"`) + replace(`"host"`, `""`) + strings.Replace(replace(`"host"`, `""`), `"A"`, `"MX"`, 1), "record 3: name is required\nrecord 3: type"},
		{"missing source", replace(`source = { kind = "interface", interface = "eth0" }`, ""), "source.kind is required"},
		{"unknown source", replace(`kind = "interface"`, `kind = "guess"`), "is unknown"},
		{"missing interface", replace(`, interface = "eth0"`, ""), "source.interface is required"},
		{"interface on public source", replace(`kind = "interface"`, `kind = "public"`), "has no effect"},
		{"duplicate record", validRecord + strings.Replace(validRecord, `"host"`, `"HOST"`, 1), "record 2: same name, zone and type as record 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := load(t, tt.content)
			if err == nil {
				t.Fatal("no error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestLoadAcceptsNames(t *testing.T) {
	for _, name := range []string{"@", "*", "*.lab", "a.b", "_srv", "xn--bcher-kva"} {
		t.Run(name, func(t *testing.T) {
			if _, err := load(t, strings.Replace(validRecord, `"host"`, `"`+name+`"`, 1)); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestLoadReportsBlankValueOnce(t *testing.T) {
	_, err := load(t, strings.Replace(validRecord, `"A"`, `" "`, 1))
	if err == nil || strings.Count(err.Error(), "type") != 1 {
		t.Errorf("error = %v, want one problem with the type", err)
	}
}

func TestLoadAcceptsLongestTTL(t *testing.T) {
	if _, err := load(t, strings.Replace(validRecord, `"5m"`, `"2147483647s"`, 1)); err != nil {
		t.Error(err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "none.toml"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want fs.ErrNotExist", err)
	}
}
