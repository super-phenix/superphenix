// Package db gives the operator read access to the Superphenix database.
package db

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// ErrNotConnected is returned when the database connection has not been established (yet).
var ErrNotConnected = errors.New("database client not initialized")

// Store is the read access the controllers need to the Superphenix database.
type Store interface {
	// Connected reports whether the database connection has been established.
	Connected() bool
	// OrganizationExists reports whether an organization with the given UUID exists.
	OrganizationExists(ctx context.Context, id string) (bool, error)
	// ProjectExists reports whether a project with the given UUID exists.
	ProjectExists(ctx context.Context, id string) (bool, error)
}

// Organization represents a Superphenix organization in the database.
type Organization struct {
	ID uuid.UUID `gorm:"primaryKey;type:uuid"`
}

// Project represents a Superphenix project in the database.
type Project struct {
	ID uuid.UUID `gorm:"primaryKey;type:uuid"`
}

// Client is a Store backed by PostgreSQL. The zero value is a valid, not yet connected client;
// Connect may be called concurrently with the existence checks.
type Client struct {
	mu sync.RWMutex
	db *gorm.DB

	// healthy is the result of the last ping made by MonitorHealth.
	healthy atomic.Bool
}

var _ Store = (*Client)(nil)

// Connect opens the connection to the Superphenix database and makes it available to the
// existence checks.
func (c *Client) Connect(host, user, password, dbname, port string) error {
	conn, err := gorm.Open(postgres.Open(dsn(host, user, password, dbname, port)), &gorm.Config{})
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.db = conn
	c.mu.Unlock()
	return nil
}

// Connected reports whether the database connection has been established.
func (c *Client) Connected() bool {
	return c.get() != nil
}

// Healthy reports whether the database answered the last ping made by MonitorHealth.
func (c *Client) Healthy() bool {
	return c.healthy.Load()
}

// Ping checks that the database answers. The connection pool is kept on failure: database/sql
// opens new connections on later queries, so the client recovers once the database is back.
func (c *Client) Ping(ctx context.Context) error {
	conn := c.get()
	if conn == nil {
		return ErrNotConnected
	}
	sqlDB, err := conn.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

// MonitorHealth pings the database every interval, each ping bounded by timeout, and caches the
// result for Healthy. It returns when ctx is cancelled.
func (c *Client) MonitorHealth(ctx context.Context, interval, timeout time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		pingCtx, cancel := context.WithTimeout(ctx, timeout)
		c.healthy.Store(c.Ping(pingCtx) == nil)
		cancel()

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// OrganizationExists checks if an organization exists in the database.
func (c *Client) OrganizationExists(ctx context.Context, id string) (bool, error) {
	return exists[Organization](ctx, c.get(), id)
}

// ProjectExists checks if a project exists in the database.
func (c *Client) ProjectExists(ctx context.Context, id string) (bool, error) {
	return exists[Project](ctx, c.get(), id)
}

func (c *Client) get() *gorm.DB {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.db
}

// dsn builds a connection URL. Using url.URL escapes credentials containing spaces, quotes or
// other special characters, which would corrupt a key/value connection string.
func dsn(host, user, password, dbname, port string) string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Path:   "/" + dbname,
	}
	switch {
	case strings.HasPrefix(host, "/"):
		// Unix socket directory: it cannot live in the URL authority, so pass it as a parameter.
		q := url.Values{"host": {host}}
		if port != "" {
			q.Set("port", port)
		}
		u.RawQuery = q.Encode()
	case port != "":
		u.Host = net.JoinHostPort(host, port)
	default:
		u.Host = host
	}
	return u.String()
}

// exists reports whether a row of type T with the given UUID exists.
func exists[T any](ctx context.Context, conn *gorm.DB, id string) (bool, error) {
	if conn == nil {
		return false, ErrNotConnected
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return false, fmt.Errorf("invalid id %q: %w", id, err)
	}

	var row T
	if err := conn.WithContext(ctx).First(&row, "id = ?", parsed).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
