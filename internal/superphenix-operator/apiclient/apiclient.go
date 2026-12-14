// Package apiclient gives the controllers access to the admin endpoints of the Superphenix API,
// through which they create the organizations and projects declared by Organization and Project
// resources.
package apiclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

// ErrNotConfigured is returned while the admin access to the Superphenix API cannot be set up,
// e.g. because the admin secret does not exist yet: the operator deploys the API, so it must run
// without it.
var ErrNotConfigured = errors.New("superphenix API admin access is not configured")

// Client is the part of the admin API the controllers use.
type Client interface {
	GetOrganization(ctx context.Context, id string) (*adminclient.Organization, error)
	CreateOrganization(ctx context.Context, id string, req adminclient.CreateOrganizationRequest) (*adminclient.Organization, error)
	GetProject(ctx context.Context, orgaID, projectID string) (*adminclient.Project, error)
	CreateProject(ctx context.Context, orgaID, projectID string, req adminclient.CreateProjectRequest) (*adminclient.Project, error)
	FindUserByEmail(ctx context.Context, email string) (*adminclient.User, error)
	GetPlatform(ctx context.Context, orgaID, projectID string) (*adminclient.Platform, error)
	EnsureArgoCD(ctx context.Context, orgaID, projectID string) error
}

var _ Client = (*adminclient.Client)(nil)

// Provider gives the controllers a Client.
type Provider interface {
	// Client returns a Client, or an error wrapping ErrNotConfigured while the admin access
	// cannot be set up.
	Client(ctx context.Context) (Client, error)
}

// defaultRefresh is how long a SecretProvider uses the admin secret before reading it again.
const defaultRefresh = time.Minute

// SecretProvider is a Provider reading the admin secret from a Kubernetes Secret. The Secret is
// read on first use and again every Refresh, so a Secret created or rotated after the operator
// started is picked up. It is safe for concurrent use.
type SecretProvider struct {
	// Reader reads the Secret. Use an uncached reader to avoid caching every Secret.
	Reader client.Reader
	// URL is the root URL of the admin server, e.g. http://superphenix-api.superphenix-system.svc:7000.
	URL string
	// Secret is the Secret holding the admin secret, under SecretKey.
	Secret    types.NamespacedName
	SecretKey string
	// StaticSecret, when set, is used instead of reading Secret.
	StaticSecret string
	// Refresh is how long the admin secret is used before being read again (default 1 minute).
	Refresh time.Duration
	// HTTPClient is used for the requests; nil uses the default of adminclient.
	HTTPClient *http.Client

	mu       sync.Mutex
	client   *adminclient.Client
	loadedAt time.Time

	healthy atomic.Bool
}

var _ Provider = (*SecretProvider)(nil)

// Client implements Provider.
func (p *SecretProvider) Client(ctx context.Context) (Client, error) {
	return p.get(ctx)
}

func (p *SecretProvider) get(ctx context.Context) (*adminclient.Client, error) {
	if p.URL == "" {
		return nil, fmt.Errorf("%w: no admin URL", ErrNotConfigured)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client != nil && time.Since(p.loadedAt) < p.refresh() {
		return p.client, nil
	}

	secret, err := p.readSecret(ctx)
	if err != nil {
		if p.client != nil {
			// Keep the last known secret: a transient read failure must not stop the reconciles.
			return p.client, nil
		}
		return nil, err
	}

	var opts []adminclient.Option
	if p.HTTPClient != nil {
		opts = append(opts, adminclient.WithHTTPClient(p.HTTPClient))
	}
	p.client = adminclient.New(p.URL, secret, opts...)
	p.loadedAt = time.Now()
	return p.client, nil
}

func (p *SecretProvider) readSecret(ctx context.Context) (string, error) {
	if p.StaticSecret != "" {
		return p.StaticSecret, nil
	}
	if p.Reader == nil {
		return "", fmt.Errorf("%w: no admin secret", ErrNotConfigured)
	}
	var secret corev1.Secret
	if err := p.Reader.Get(ctx, p.Secret, &secret); err != nil {
		return "", fmt.Errorf("%w: reading Secret %s: %w", ErrNotConfigured, p.Secret, err)
	}
	value := string(secret.Data[p.SecretKey])
	if value == "" {
		return "", fmt.Errorf("%w: Secret %s has no %q key", ErrNotConfigured, p.Secret, p.SecretKey)
	}
	return value, nil
}

func (p *SecretProvider) refresh() time.Duration {
	if p.Refresh > 0 {
		return p.Refresh
	}
	return defaultRefresh
}

// Healthy reports whether the admin API answered the last ping made by MonitorHealth.
func (p *SecretProvider) Healthy() bool {
	return p.healthy.Load()
}

// Ping checks that the admin API answers and accepts the admin secret.
func (p *SecretProvider) Ping(ctx context.Context) error {
	c, err := p.get(ctx)
	if err != nil {
		return err
	}
	return c.Ping(ctx)
}

// MonitorHealth pings the admin API every interval, each ping bounded by timeout, and caches the
// result for Healthy. It returns when ctx is cancelled.
func (p *SecretProvider) MonitorHealth(ctx context.Context, interval, timeout time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		pingCtx, cancel := context.WithTimeout(ctx, timeout)
		p.healthy.Store(p.Ping(pingCtx) == nil)
		cancel()

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
