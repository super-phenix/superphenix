package adminclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Errors matched by an *Error with errors.Is.
var (
	// ErrNotFound: the organization or project does not exist (404).
	ErrNotFound = errors.New("not found")
	// ErrUnauthorized: the admin secret was rejected (401).
	ErrUnauthorized = errors.New("unauthorized")
)

// maxErrorBody bounds how much of an error response is kept in an *Error.
const maxErrorBody = 1024

// Error is an unexpected status answered by the admin API.
type Error struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("superphenix admin API: %s %s: %d %s",
		e.Method, e.Path, e.StatusCode, http.StatusText(e.StatusCode))
	if e.Body != "" {
		msg += ": " + e.Body
	}
	return msg
}

// Is maps the status code to the sentinel errors.
func (e *Error) Is(target error) bool {
	switch target {
	case ErrNotFound:
		return e.StatusCode == http.StatusNotFound
	case ErrUnauthorized:
		return e.StatusCode == http.StatusUnauthorized
	}
	return false
}

// Client calls the admin endpoints of the Superphenix API. It is safe for concurrent use.
type Client struct {
	baseURL string
	secret  string
	http    *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithHTTPClient replaces the default HTTP client, which times out after 30 seconds.
func WithHTTPClient(c *http.Client) Option {
	return func(cl *Client) { cl.http = c }
}

// New returns a client of the admin server at baseURL (e.g. http://superphenix-api:7000),
// authenticated with the admin secret.
func New(baseURL, secret string, opts ...Option) *Client {
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		secret:  secret,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Ping checks that the admin server answers and accepts the secret.
func (c *Client) Ping(ctx context.Context) error {
	return c.get(ctx, PingPath, nil)
}

// GetOrganization returns the organization with the given id, or ErrNotFound.
func (c *Client) GetOrganization(ctx context.Context, id string) (*Organization, error) {
	var out Organization
	if err := c.get(ctx, fmt.Sprintf(OrganizationPath, url.PathEscape(id)), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetProject returns the project with the given id in the organization, or ErrNotFound (also
// when the project belongs to another organization).
func (c *Client) GetProject(ctx context.Context, orgaID, projectID string) (*Project, error) {
	var out Project
	if err := c.get(ctx, projectPath(orgaID, projectID), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetPlatform returns what the platform provides to the GitOps resources of a project, in the
// availability zones whose Argo CD destination is one of destinations.
func (c *Client) GetPlatform(ctx context.Context, orgaID, projectID string, destinations ...string) (*Platform, error) {
	var out Platform
	path := fmt.Sprintf(PlatformPath, url.PathEscape(orgaID), url.PathEscape(projectID))
	if len(destinations) > 0 {
		path += "?" + url.Values{DestinationParam: destinations}.Encode()
	}
	if err := c.get(ctx, path, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func projectPath(orgaID, projectID string) string {
	return fmt.Sprintf(ProjectPath, url.PathEscape(orgaID), url.PathEscape(projectID))
}

// get sends a GET request to the admin API and decodes the response into out, unless it is nil.
func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, http.NoBody)
	if err != nil {
		return err
	}
	req.Header.Set(SecretHeader, c.secret)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return &Error{Method: http.MethodGet, Path: path, StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("superphenix admin API: GET %s: decoding the response: %w", path, err)
	}
	return nil
}
