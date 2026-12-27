// SPDX-License-Identifier: GPL-3.0-only

package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/libdns/cloudflare"

	"github.com/joncbenderkh/waymark/internal/config"
	"github.com/joncbenderkh/waymark/internal/credential"
)

// maxErrorBody is far more than Cloudflare's JSON errors need.
const maxErrorBody = 1 << 20

// newCloudflare needs an API token limited to the one zone, with the
// permissions Zone / Zone / Read and Zone / DNS / Edit.
func newCloudflare(credentials credential.Lookup) (Provider, error) {
	token, err := credentials("cloudflare-api-token")
	if err != nil {
		return nil, err
	}
	return &cloudflare.Provider{APIToken: token, HTTPClient: cloudflareClient{http.DefaultClient}}, nil
}

// cloudflareClient works around two limits of the Cloudflare package. It lists
// the whole zone and fails on the first record it cannot parse, so an unrelated
// record could block every update: listings are limited to the type waymark
// manages. It also expects every answer to be JSON, so an outage would look like
// a parsing error: other error pages are reported by their HTTP status.
type cloudflareClient struct{ next cloudflare.HTTPClient }

func (c cloudflareClient) Do(req *http.Request) (*http.Response, error) {
	query := req.URL.Query()
	if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/dns_records") && !query.Has("type") {
		req = req.Clone(req.Context())
		query.Set("type", config.TypeA)
		req.URL.RawQuery = query.Encode()
	}
	resp, err := c.next.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < http.StatusBadRequest {
		return resp, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	_ = resp.Body.Close()
	if err != nil || !json.Valid(body) {
		return nil, fmt.Errorf("%s %s: HTTP status %s", req.Method, req.URL.Path, resp.Status)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}
