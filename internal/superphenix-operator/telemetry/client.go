package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ingestPath is the path on the telemetry endpoint that accepts Reports.
const ingestPath = "/v1/telemetry"

// Client posts Reports to a telemetry endpoint over HTTPS.
type Client struct {
	endpoint   string
	httpClient *http.Client
}

// NewClient builds a Client. The endpoint may be either a bare base URL
// (e.g. https://telemetry.superphenix.net) or the full ingest URL; the
// ingest path is appended only when it is missing.
func NewClient(endpoint string) *Client {
	return &Client{
		endpoint: normalizeEndpoint(endpoint),
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			// Never follow a redirect to a non-HTTPS (non-loopback) location: reports must not be downgraded to clear text.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return fmt.Errorf("stopped after 5 redirects")
				}
				return checkTransport(req.URL)
			},
		},
	}
}

// Push serialises the report and POSTs it to the endpoint.
func (c *Client) Push(ctx context.Context, report Report) error {
	body, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("marshal telemetry report: %w", err)
	}

	if len(body) > MaxBodyBytes {
		return fmt.Errorf("telemetry report exceeds %d bytes", MaxBodyBytes)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build telemetry request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("post telemetry: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Drain a bounded amount of the body so the connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode >= 400 {
		return fmt.Errorf("telemetry endpoint returned %s", resp.Status)
	}
	return nil
}

// normalizeEndpoint normalizes the telemetry endpoint URL to add the ingest path if it is missing.
func normalizeEndpoint(endpoint string) string {
	endpoint = strings.TrimRight(endpoint, "/")
	if strings.HasSuffix(endpoint, ingestPath) {
		return endpoint
	}
	return endpoint + ingestPath
}

// ValidateEndpoint checks that the telemetry endpoint is an absolute HTTPS URL. Plain HTTP is only
// accepted for loopback hosts (local development and tests).
func ValidateEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("invalid telemetry endpoint: %w", err)
	}
	if u.Host == "" {
		return fmt.Errorf("invalid telemetry endpoint %q: missing host", endpoint)
	}
	return checkTransport(u)
}

// checkTransport rejects URLs that would send data in clear text over a non-loopback network.
func checkTransport(u *url.URL) error {
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("telemetry endpoint %q must use https", u.Redacted())
}
