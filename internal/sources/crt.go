// Package sources provides clients that discover subdomains from external sources.
package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/raulmoracode/subatlas/internal/domain"
)

const DefaultCRTBaseURL = "https://crt.sh"

const (
	crtUserAgent        = "subatlas/1.0"
	defaultHTTPTimeout  = 30 * time.Second
	maxCRTResponseBytes = 32 << 20
)

// CRTClient queries crt.sh certificate transparency logs for subdomains.
type CRTClient struct {
	Client  *http.Client
	BaseURL string
}

// NewCRTClient returns a CRTClient using client or a 30s-timeout default.
func NewCRTClient(client *http.Client) *CRTClient {
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &CRTClient{Client: client, BaseURL: DefaultCRTBaseURL}
}

// Fetch requests certificate names for baseDomain from crt.sh and returns the
// unique subdomains strictly beneath it.
func (c *CRTClient) Fetch(ctx context.Context, baseDomain string) ([]string, error) {
	baseURL := c.BaseURL
	if baseURL == "" {
		baseURL = DefaultCRTBaseURL
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/?q=%25." + url.QueryEscape(baseDomain) + "&output=json"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("crt.sh: create request: %w", err)
	}
	req.Header.Set("User-Agent", crtUserAgent)

	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("crt.sh: request %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("crt.sh: unexpected HTTP status %s", resp.Status)
	}
	names, err := ParseCRT(resp.Body, baseDomain)
	if err != nil {
		return nil, fmt.Errorf("crt.sh: parse response: %w", err)
	}
	return names, nil
}

type crtEntry struct {
	CommonName string `json:"common_name"`
	NameValue  string `json:"name_value"`
}

// ParseCRT parses a crt.sh JSON array and returns unique sorted subdomains
// strictly beneath baseDomain.
func ParseCRT(r io.Reader, baseDomain string) ([]string, error) {
	return parseCRT(r, baseDomain, maxCRTResponseBytes)
}

func parseCRT(r io.Reader, baseDomain string, maxBytes int64) ([]string, error) {
	base, err := domain.Normalize(baseDomain)
	if err != nil {
		return nil, fmt.Errorf("crt.sh: invalid base domain %q: %w", baseDomain, err)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("crt.sh: read response: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("crt.sh: response exceeds %d bytes", maxBytes)
	}
	var entries []crtEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("crt.sh: decode response: %w", err)
	}

	suffix := "." + base
	seen := make(map[string]struct{})
	for _, entry := range entries {
		for _, raw := range []string{entry.NameValue, entry.CommonName} {
			for _, line := range strings.Split(raw, "\n") {
				name := strings.TrimSpace(line)
				name = strings.TrimPrefix(name, "*.")
				if name == "" {
					continue
				}
				normalized, err := domain.Normalize(name)
				if err != nil {
					continue
				}
				if !strings.HasSuffix(normalized, suffix) {
					continue
				}
				seen[normalized] = struct{}{}
			}
		}
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}
