// Package dbtest provides an in-memory db.Store for controller tests.
package dbtest

import (
	"context"
	"sync"

	"github.com/super-phenix/superphenix/internal/superphenix-operator/db"
)

// Fake is an in-memory db.Store. The zero value is not connected and knows no IDs.
// It is safe for concurrent use.
type Fake struct {
	mu            sync.Mutex
	connected     bool
	organizations map[string]bool
	projects      map[string]bool
	err           error
}

var _ db.Store = (*Fake)(nil)

// NewConnected returns a connected Fake that knows no IDs.
func NewConnected() *Fake {
	return &Fake{connected: true}
}

// SetConnected sets the value returned by Connected.
func (f *Fake) SetConnected(connected bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connected = connected
}

// SetError makes every existence check return err; nil clears it.
func (f *Fake) SetError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// AddOrganization registers organization IDs as existing.
func (f *Fake) AddOrganization(ids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.organizations == nil {
		f.organizations = map[string]bool{}
	}
	for _, id := range ids {
		f.organizations[id] = true
	}
}

// AddProject registers project IDs as existing.
func (f *Fake) AddProject(ids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.projects == nil {
		f.projects = map[string]bool{}
	}
	for _, id := range ids {
		f.projects[id] = true
	}
}

// Connected implements db.Store.
func (f *Fake) Connected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected
}

// OrganizationExists implements db.Store.
func (f *Fake) OrganizationExists(_ context.Context, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkLocked(); err != nil {
		return false, err
	}
	return f.organizations[id], nil
}

// ProjectExists implements db.Store.
func (f *Fake) ProjectExists(_ context.Context, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.checkLocked(); err != nil {
		return false, err
	}
	return f.projects[id], nil
}

func (f *Fake) checkLocked() error {
	if !f.connected {
		return db.ErrNotConnected
	}
	return f.err
}
