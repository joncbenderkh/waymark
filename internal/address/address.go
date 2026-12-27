// SPDX-License-Identifier: GPL-3.0-only

// Package address finds the host's current IPv4 address.
package address

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/joncbenderkh/waymark/internal/config"
)

// publicURL answers with the caller's address as plain text.
const publicURL = "https://api.ipify.org"

// maxPublicResponse is far more than any address needs.
const maxPublicResponse = 256

// Lookup returns the address that source describes.
func Lookup(ctx context.Context, source config.Source) (netip.Addr, error) {
	switch source.Kind {
	case config.SourceInterface:
		return fromInterface(source.Interface)
	case config.SourcePublic:
		return fromPublic(ctx, publicClient(), publicURL)
	default:
		return netip.Addr{}, fmt.Errorf("unknown address source %q", source.Kind)
	}
}

func fromInterface(name string) (netip.Addr, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("interface %s: %w", name, err)
	}
	if iface.Flags&net.FlagUp == 0 {
		return netip.Addr{}, fmt.Errorf("interface %s is down", name)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return netip.Addr{}, fmt.Errorf("interface %s: %w", name, err)
	}
	addr, err := firstUsable(addrs)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("interface %s: %w", name, err)
	}
	return addr, nil
}

// firstUsable returns the first address other hosts can reach. Private ranges
// count: a record may point at a LAN address on purpose.
func firstUsable(addrs []net.Addr) (netip.Addr, error) {
	for _, a := range addrs {
		prefix, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		if addr := prefix.Addr().Unmap(); addr.Is4() && addr.IsGlobalUnicast() {
			return addr, nil
		}
	}
	return netip.Addr{}, errors.New("no usable IPv4 address")
}

// publicClient connects directly over IPv4: through a proxy, the service would
// see the proxy's address.
func publicClient() *http.Client {
	dialer := &net.Dialer{}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp4", addr)
		},
		DisableKeepAlives: true,
	}}
}

func fromPublic(ctx context.Context, client *http.Client, url string) (addr netip.Addr, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("public address: %w", err)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return netip.Addr{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return netip.Addr{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return netip.Addr{}, fmt.Errorf("%s answered %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPublicResponse))
	if err != nil {
		return netip.Addr{}, err
	}
	addr, err = netip.ParseAddr(strings.TrimSpace(string(body)))
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%s did not answer with an address: %w", url, err)
	}
	if !addr.Is4() || !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return netip.Addr{}, fmt.Errorf("%s answered %s, which is not a public IPv4 address", url, addr)
	}
	return addr, nil
}
