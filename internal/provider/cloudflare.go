// SPDX-License-Identifier: GPL-3.0-only

package provider

import (
	"github.com/libdns/cloudflare"

	"github.com/joncbenderkh/waymark/internal/credential"
)

// newCloudflare needs an API token limited to the one zone, with the
// permissions Zone / Zone / Read and Zone / DNS / Edit.
func newCloudflare(credentials credential.Lookup) (Provider, error) {
	token, err := credentials("cloudflare-api-token")
	if err != nil {
		return nil, err
	}
	return &cloudflare.Provider{APIToken: token}, nil
}
