// SPDX-License-Identifier: GPL-3.0-only

// Package provider maps the provider names used in the config to DNS providers.
package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/libdns/libdns"

	"github.com/joncbenderkh/waymark/internal/credential"
)

// Provider is all that the rest of waymark needs from a DNS provider.
type Provider interface {
	libdns.RecordGetter
	libdns.RecordSetter
	// NameServers returns the name servers the provider assigned to the zone.
	NameServers(ctx context.Context, zone string) ([]string, error)
}

var constructors = map[string]func(credential.Lookup) (Provider, error){
	"cloudflare": newCloudflare,
}

// New returns the provider with the given name.
func New(name string, credentials credential.Lookup) (Provider, error) {
	construct, ok := constructors[name]
	if !ok {
		known := slices.Sorted(maps.Keys(constructors))
		return nil, fmt.Errorf("unknown provider %q; known: %s", name, strings.Join(known, ", "))
	}
	p, err := construct(credentials)
	if err != nil {
		return nil, fmt.Errorf("provider %s: %w", name, err)
	}
	return p, nil
}
