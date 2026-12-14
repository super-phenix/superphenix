package adminclient

import (
	"bytes"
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
	// ErrNotFound: the organization, project or user does not exist (404).
	ErrNotFound = errors.New("not found")
	// ErrConflict: the id is already taken, or several users have the email (409).
	ErrConflict = errors.New("conflict")
	// ErrOwnerNotFound: the owner of the organization to create is not a known user (422).
	ErrOwnerNotFound = errors.New("owner not found")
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
	case ErrConflict:
		return e.StatusCode == http.StatusConflict
	case ErrOwnerNotFound:
		return e.StatusCode == http.StatusUnprocessableEntity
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
	return c.do(ctx, http.MethodGet, PingPath, nil, nil)
}

// GetOrganization returns the organization with the given id, or ErrNotFound.
func (c *Client) GetOrganization(ctx context.Context, id string) (*Organization, error) {
	var out Organization
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf(OrganizationPath, url.PathEscape(id)), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateOrganization creates the organization with the given id, with its default groups and
// default project. It returns ErrConflict when the id is taken and ErrOwnerNotFound when the
// owner is not a known user.
func (c *Client) CreateOrganization(
	ctx context.Context, id string, req CreateOrganizationRequest,
) (*Organization, error) {
	var out Organization
	if err := c.do(ctx, http.MethodPut, fmt.Sprintf(OrganizationPath, url.PathEscape(id)), req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetProject returns the project with the given id in the organization, or ErrNotFound (also
// when the project belongs to another organization).
func (c *Client) GetProject(ctx context.Context, orgaID, projectID string) (*Project, error) {
	var out Project
	if err := c.do(ctx, http.MethodGet, projectPath(orgaID, projectID), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateProject creates the project with the given id in the organization. It returns
// ErrNotFound when the organization does not exist and ErrConflict when the id is taken, in this
// organization or another one.
func (c *Client) CreateProject(
	ctx context.Context, orgaID, projectID string, req CreateProjectRequest,
) (*Project, error) {
	var out Project
	if err := c.do(ctx, http.MethodPut, projectPath(orgaID, projectID), req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// FindUserByEmail returns the user with the given email, compared case-insensitively. It returns
// ErrNotFound when no user has it and ErrConflict when several do.
func (c *Client) FindUserByEmail(ctx context.Context, email string) (*User, error) {
	var out User
	if err := c.do(ctx, http.MethodGet, UserPath+"?"+url.Values{"email": {email}}.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetPlatform returns what the platform provides to the GitOps resources of a project.
func (c *Client) GetPlatform(ctx context.Context, orgaID, projectID string) (*Platform, error) {
	var out Platform
	path := fmt.Sprintf(PlatformPath, url.PathEscape(orgaID), url.PathEscape(projectID))
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EnsureArgoCD creates or updates the Argo CD namespace and AppProject of a project, where its
// Applications live.
func (c *Client) EnsureArgoCD(ctx context.Context, orgaID, projectID string) error {
	path := fmt.Sprintf(ArgoCDPath, url.PathEscape(orgaID), url.PathEscape(projectID))
	return c.do(ctx, http.MethodPut, path, nil, nil)
}

func projectPath(orgaID, projectID string) string {
	return fmt.Sprintf(ProjectPath, url.PathEscape(orgaID), url.PathEscape(projectID))
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set(SecretHeader, c.secret)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return &Error{Method: method, Path: path, StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("superphenix admin API: %s %s: decoding the response: %w", method, path, err)
	}
	return nil
}
