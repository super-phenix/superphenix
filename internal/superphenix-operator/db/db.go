// Package db gives the operator read access to the Superphenix database.
package db

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// ErrNotConnected is returned when the database connection has not been established (yet).
var ErrNotConnected = errors.New("database client not initialized")

var (
	mu     sync.RWMutex
	client *gorm.DB
)

// Organization represents a Superphenix organization in the database.
type Organization struct {
	ID uuid.UUID `gorm:"primaryKey;type:uuid"`
}

// Project represents a Superphenix project in the database.
type Project struct {
	ID uuid.UUID `gorm:"primaryKey;type:uuid"`
}

// InitDatabase connects to the Superphenix database and makes the connection available to the
// existence checks. It is safe to call concurrently with them.
func InitDatabase(host, user, password, dbname, port string) error {
	c, err := gorm.Open(postgres.Open(dsn(host, user, password, dbname, port)), &gorm.Config{})
	if err != nil {
		return err
	}

	mu.Lock()
	client = c
	mu.Unlock()
	return nil
}

// Connected reports whether the database connection has been established.
func Connected() bool {
	return get() != nil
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

func get() *gorm.DB {
	mu.RLock()
	defer mu.RUnlock()
	return client
}

// OrganizationExists checks if an organization exists in the database.
func OrganizationExists(id string) (bool, error) {
	return exists[Organization](id)
}

// ProjectExists checks if a project exists in the database.
func ProjectExists(id string) (bool, error) {
	return exists[Project](id)
}

// exists reports whether a row of type T with the given UUID exists.
func exists[T any](id string) (bool, error) {
	c := get()
	if c == nil {
		return false, ErrNotConnected
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return false, fmt.Errorf("invalid id %q: %w", id, err)
	}

	var row T
	if err := c.First(&row, "id = ?", parsed).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
