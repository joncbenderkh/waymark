// SPDX-License-Identifier: GPL-3.0-only

// Package config reads and validates the file that lists the records to keep
// up to date. It holds no credentials.
package config

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// SourceKind says where a record's address comes from.
type SourceKind string

const (
	// SourceInterface reads the address of a named network interface.
	SourceInterface SourceKind = "interface"
	// SourcePublic asks an external service which address it sees.
	SourcePublic SourceKind = "public"
)

// TypeA is the only record type supported so far.
const TypeA = "A"

// Config is the whole config file.
type Config struct {
	Records []Record `toml:"records"`
}

// Record is one DNS record to keep up to date.
type Record struct {
	// Name is relative to Zone; "@" is the zone itself.
	Name string `toml:"name"`
	Zone string `toml:"zone"`
	Type string `toml:"type"`
	// TTL is zero when the record's current TTL should be kept.
	TTL      time.Duration `toml:"ttl"`
	Provider string        `toml:"provider"`
	Source   Source        `toml:"source"`
}

// Source selects a record's address.
type Source struct {
	Kind SourceKind `toml:"kind"`
	// Interface is set only for SourceInterface.
	Interface string `toml:"interface"`
}

// Load reads the config file at path and validates it.
func Load(path string) (*Config, error) {
	var cfg Config
	meta, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		keys := make([]string, len(unknown))
		for i, key := range unknown {
			keys[i] = key.String()
		}
		return nil, fmt.Errorf("%s: unknown keys: %s", path, strings.Join(keys, ", "))
	}
	cfg.normalize()
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &cfg, nil
}

// normalize gives names that DNS treats as equal one spelling.
func (c *Config) normalize() {
	for i := range c.Records {
		r := &c.Records[i]
		r.Name = strings.ToLower(r.Name)
		r.Zone = strings.ToLower(strings.TrimSuffix(r.Zone, "."))
		r.Type = strings.ToUpper(r.Type)
	}
}

func (c *Config) validate() error {
	if len(c.Records) == 0 {
		return errors.New("no records configured")
	}

	type recordKey struct{ name, zone, recordType string }
	seen := make(map[recordKey]int)

	var errs []error
	for i, r := range c.Records {
		number := i + 1
		if err := r.validate(); err != nil {
			errs = append(errs, fmt.Errorf("record %d: %w", number, err))
			continue
		}
		key := recordKey{r.Name, r.Zone, r.Type}
		if first, ok := seen[key]; ok {
			errs = append(errs, fmt.Errorf("record %d: same name, zone and type as record %d", number, first))
			continue
		}
		seen[key] = number
	}
	return errors.Join(errs...)
}

func (r Record) validate() error {
	var errs []error
	for _, field := range []struct{ key, value string }{
		{"name", r.Name},
		{"zone", r.Zone},
		{"type", r.Type},
		{"provider", r.Provider},
	} {
		if field.value == "" {
			errs = append(errs, fmt.Errorf("%s is required", field.key))
		}
	}
	if r.Zone != "" {
		name := strings.TrimSuffix(r.Name, ".")
		if name == r.Zone || strings.HasSuffix(name, "."+r.Zone) || name != r.Name {
			errs = append(errs, fmt.Errorf("name %q must be relative to the zone", r.Name))
		}
	}
	if r.Type != "" && r.Type != TypeA {
		errs = append(errs, fmt.Errorf("type %q is not supported; use %q", r.Type, TypeA))
	}
	if r.TTL < 0 || r.TTL%time.Second != 0 {
		errs = append(errs, fmt.Errorf("ttl %s must be a positive number of whole seconds", r.TTL))
	}
	if err := r.Source.validate(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (s Source) validate() error {
	switch s.Kind {
	case "":
		return errors.New("source.kind is required")
	case SourceInterface:
		if s.Interface == "" {
			return fmt.Errorf("source.interface is required when source.kind is %q", s.Kind)
		}
	case SourcePublic:
		if s.Interface != "" {
			return fmt.Errorf("source.interface has no effect when source.kind is %q", s.Kind)
		}
	default:
		return fmt.Errorf("source.kind %q is unknown; use %q or %q", s.Kind, SourceInterface, SourcePublic)
	}
	return nil
}
