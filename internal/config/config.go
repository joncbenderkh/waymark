// SPDX-License-Identifier: GPL-3.0-only

// Package config reads and validates the file that lists the records to keep
// up to date. It holds no credentials.
package config

import (
	"errors"
	"fmt"
	"slices"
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

// Limits set by RFC 1035 and, for the TTL, RFC 2181.
const (
	maxLabelLength  = 63
	maxDomainLength = 253
	maxTTL          = (1<<31 - 1) * time.Second
)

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
	// TTL is nil when the record's current TTL should be kept.
	TTL      *TTL   `toml:"ttl"`
	Provider string `toml:"provider"`
	Source   Source `toml:"source"`
}

// TTL is a record's time to live, written in the file as a duration string.
type TTL time.Duration

// UnmarshalTOML accepts only strings: the decoder would read a bare 300 as
// nanoseconds, where DNS users expect seconds.
func (t *TTL) UnmarshalTOML(value any) error {
	text, ok := value.(string)
	if !ok {
		return fmt.Errorf("ttl %v must be a string such as \"5m\" or \"300s\"", value)
	}
	duration, err := time.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("ttl: %w", err)
	}
	*t = TTL(duration)
	return nil
}

func (t TTL) validate() error {
	duration := time.Duration(t)
	if duration <= 0 || duration > maxTTL || duration%time.Second != 0 {
		return fmt.Errorf("ttl %s must be whole seconds, from 1s to %ds", duration, maxTTL/time.Second)
	}
	return nil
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
	if unknown := unknownKeys(meta); len(unknown) > 0 {
		return nil, fmt.Errorf("%s: unknown keys: %s", path, strings.Join(unknown, ", "))
	}
	cfg.normalize()
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &cfg, nil
}

// unknownKeys lists the keys that are not spelled exactly as documented. The
// decoder ignores case, so "name" and "Name" would otherwise set the same field
// in random order.
func unknownKeys(meta toml.MetaData) []string {
	var unknown []string
	for _, key := range meta.Undecoded() {
		unknown = append(unknown, key.String())
	}
	for _, key := range meta.Keys() {
		if name := key.String(); strings.ContainsFunc(name, notInKey) && !slices.Contains(unknown, name) {
			unknown = append(unknown, name)
		}
	}
	return unknown
}

// notInKey reports characters that no documented key, dotted path included, has.
func notInKey(c rune) bool {
	return (c < 'a' || c > 'z') && c != '.'
}

// normalize gives names that DNS treats as equal one spelling.
func (c *Config) normalize() {
	for i := range c.Records {
		r := &c.Records[i]
		r.Name = lowerASCII(r.Name)
		r.Zone = lowerASCII(strings.TrimSuffix(r.Zone, "."))
		r.Type = strings.ToUpper(r.Type)
	}
}

// lowerASCII leaves other characters for validation to reject: some of them,
// such as the Kelvin sign, have an ASCII letter as their lowercase form.
func lowerASCII(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'A' && c <= 'Z' {
			return c + 'a' - 'A'
		}
		return c
	}, s)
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
		if problems := r.validate(); len(problems) > 0 {
			for _, err := range problems {
				errs = append(errs, fmt.Errorf("record %d: %w", number, err))
			}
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

func (r Record) validate() []error {
	var errs []error
	present := func(key, value string) bool {
		err := requireText(key, value)
		if err != nil {
			errs = append(errs, err)
		}
		return err == nil
	}

	hasName, hasZone := present("name", r.Name), present("zone", r.Zone)
	if hasName && hasZone {
		if err := validateDomain(r.Name, r.Zone); err != nil {
			errs = append(errs, err)
		}
	}
	if present("type", r.Type) && r.Type != TypeA {
		errs = append(errs, fmt.Errorf("type %q is not supported; use %q", r.Type, TypeA))
	}
	present("provider", r.Provider)
	if r.TTL != nil {
		if err := r.TTL.validate(); err != nil {
			errs = append(errs, err)
		}
	}
	if err := r.Source.validate(); err != nil {
		errs = append(errs, err)
	}
	return errs
}

func requireText(key, value string) error {
	switch strings.TrimSpace(value) {
	case "":
		return fmt.Errorf("%s is required", key)
	case value:
		return nil
	default:
		return fmt.Errorf("%s %q has surrounding spaces", key, value)
	}
}

// validateDomain checks a record name and the zone it is relative to.
func validateDomain(name, zone string) error {
	if err := validateLabels(zone); err != nil {
		return fmt.Errorf("zone %q: %w", zone, err)
	}
	if name == "@" {
		return nil
	}
	if name == zone || strings.HasSuffix(name, "."+zone) || strings.HasSuffix(name, ".") {
		return fmt.Errorf("name %q must be relative to the zone", name)
	}
	if name != "*" {
		if err := validateLabels(strings.TrimPrefix(name, "*.")); err != nil {
			return fmt.Errorf("name %q: %w", name, err)
		}
	}
	if len(name)+len(".")+len(zone) > maxDomainLength {
		return fmt.Errorf("name %q with its zone is longer than %d characters", name, maxDomainLength)
	}
	return nil
}

func validateLabels(domain string) error {
	if len(domain) > maxDomainLength {
		return fmt.Errorf("longer than %d characters", maxDomainLength)
	}
	for label := range strings.SplitSeq(domain, ".") {
		if label == "" {
			return errors.New("empty label")
		}
		if len(label) > maxLabelLength {
			return fmt.Errorf("label %q is longer than %d characters", label, maxLabelLength)
		}
		if strings.ContainsFunc(label, notInLabel) {
			return fmt.Errorf("label %q may hold only letters, digits, hyphens and underscores", label)
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return fmt.Errorf("label %q starts or ends with a hyphen", label)
		}
	}
	return nil
}

func notInLabel(c rune) bool {
	return (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_'
}

func (s Source) validate() error {
	switch s.Kind {
	case "":
		return errors.New("source.kind is required")
	case SourceInterface:
		return requireText("source.interface", s.Interface)
	case SourcePublic:
		if s.Interface != "" {
			return fmt.Errorf("source.interface has no effect when source.kind is %q", s.Kind)
		}
	default:
		return fmt.Errorf("source.kind %q is unknown; use %q or %q", s.Kind, SourceInterface, SourcePublic)
	}
	return nil
}
