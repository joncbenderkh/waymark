// SPDX-License-Identifier: GPL-3.0-only

package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/joncbenderkh/waymark/internal/provider"
)

// authorityTimeout is well below recordTimeout, so that a check that hangs
// leaves time to update the record.
const authorityTimeout = 10 * time.Second

// errServedElsewhere means that the zone's public name servers are not the
// provider's, so a write there would have no effect.
var errServedElsewhere = errors.New("the provider does not serve this zone")

// LookupNameServers returns the zone's public name servers.
func LookupNameServers(ctx context.Context, zone string) ([]string, error) {
	records, err := net.DefaultResolver.LookupNS(ctx, zone)
	if err != nil {
		return nil, err
	}
	hosts := make([]string, len(records))
	for i, r := range records {
		hosts[i] = r.Host
	}
	return hosts, nil
}

// checkAuthority returns errServedElsewhere when none of the zone's public name
// servers is the provider's. Any other error means that it could not tell. One
// match is enough, because a zone can have several providers.
func (u *Updater) checkAuthority(ctx context.Context, logger *slog.Logger, p provider.Provider, zone string) error {
	ctx, cancel := context.WithTimeout(ctx, authorityTimeout)
	defer cancel()

	public, err := u.NameServers(ctx, zone)
	if err != nil {
		return fmt.Errorf("look up the zone's name servers: %w", err)
	}
	assigned, err := p.NameServers(ctx, zone)
	if err != nil {
		return fmt.Errorf("ask the provider for the zone's name servers: %w", err)
	}
	public, assigned = hostNames(public), hostNames(assigned)
	if len(public) == 0 || len(assigned) == 0 {
		return fmt.Errorf("no name servers to compare: public %v, provider %v", public, assigned)
	}

	foreign := slices.DeleteFunc(slices.Clone(public), func(host string) bool {
		return slices.Contains(assigned, host)
	})
	if len(foreign) == len(public) {
		return fmt.Errorf("%w: its public name servers are %s, the provider's are %s",
			errServedElsewhere, strings.Join(public, ", "), strings.Join(assigned, ", "))
	}
	if len(foreign) > 0 {
		logger.Warn("some of the zone's public name servers are not the provider's; they may answer with another address", "nameservers", strings.Join(foreign, ", "))
	}
	return nil
}

// hostNames gives equal host names one spelling and a stable order.
func hostNames(hosts []string) []string {
	names := make([]string, len(hosts))
	for i, host := range hosts {
		names[i] = strings.ToLower(strings.TrimSuffix(host, "."))
	}
	slices.Sort(names)
	return names
}
