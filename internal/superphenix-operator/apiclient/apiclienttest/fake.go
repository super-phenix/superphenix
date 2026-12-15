// Package apiclienttest provides an in-memory apiclient.Provider for controller tests.
package apiclienttest

import (
	"context"
	"slices"
	"sync"

	"github.com/super-phenix/superphenix/internal/superphenix-operator/apiclient"
	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

// Fake is an in-memory admin API, usable as an apiclient.Provider and an apiclient.Client. The
// zero value is configured and empty. It is safe for concurrent use.
type Fake struct {
	mu            sync.Mutex
	unconfigured  bool
	err           error
	organizations map[string]adminclient.Organization
	projects      map[string]adminclient.Project
	zones         []adminclient.AvailabilityZone
}

var (
	_ apiclient.Provider = (*Fake)(nil)
	_ apiclient.Client   = (*Fake)(nil)
)

// Client implements apiclient.Provider.
func (f *Fake) Client(context.Context) (apiclient.Client, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unconfigured {
		return nil, apiclient.ErrNotConfigured
	}
	return f, nil
}

// SetConfigured sets whether Client returns the Fake or apiclient.ErrNotConfigured.
func (f *Fake) SetConfigured(configured bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unconfigured = !configured
}

// SetError makes every call return err; nil clears it.
func (f *Fake) SetError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// AddOrganization registers an existing organization.
func (f *Fake) AddOrganization(o adminclient.Organization) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.organizations == nil {
		f.organizations = map[string]adminclient.Organization{}
	}
	f.organizations[o.ID] = o
}

// DeleteOrganization removes an organization, as if deleted through the API.
func (f *Fake) DeleteOrganization(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.organizations, id)
}

// AddProject registers an existing project.
func (f *Fake) AddProject(p adminclient.Project) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.projects == nil {
		f.projects = map[string]adminclient.Project{}
	}
	f.projects[p.ID] = p
}

// DeleteProject removes a project, as if deleted through the API.
func (f *Fake) DeleteProject(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.projects, id)
}

// SetAvailabilityZones sets the availability zones of the platform of every project.
func (f *Fake) SetAvailabilityZones(zones ...adminclient.AvailabilityZone) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.zones = zones
}

// GetOrganization implements apiclient.Client.
func (f *Fake) GetOrganization(_ context.Context, id string) (*adminclient.Organization, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	o, ok := f.organizations[id]
	if !ok {
		return nil, status(404)
	}
	return &o, nil
}

// GetProject implements apiclient.Client.
func (f *Fake) GetProject(_ context.Context, orgaID, projectID string) (*adminclient.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.findProject(orgaID, projectID); err != nil {
		return nil, err
	}
	p := f.projects[projectID]
	return &p, nil
}

// GetPlatform implements apiclient.Client: the platform of an existing project has the zones set
// by SetAvailabilityZones, restricted to destinations when there are some.
func (f *Fake) GetPlatform(_ context.Context, orgaID, projectID string, destinations ...string) (*adminclient.Platform, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.findProject(orgaID, projectID); err != nil {
		return nil, err
	}
	platform := &adminclient.Platform{AvailabilityZones: []adminclient.AvailabilityZone{}}
	for _, zone := range f.zones {
		if len(destinations) == 0 || slices.Contains(destinations, zone.Destination) {
			platform.AvailabilityZones = append(platform.AvailabilityZones, zone)
		}
	}
	return platform, nil
}

// findProject returns the configured error, or a 404 when the project does not exist in the
// organization. The caller holds the lock.
func (f *Fake) findProject(orgaID, projectID string) error {
	if f.err != nil {
		return f.err
	}
	if p, ok := f.projects[projectID]; !ok || p.OrganizationID != orgaID {
		return status(404)
	}
	return nil
}

func status(code int) error {
	return &adminclient.Error{Method: "FAKE", Path: "/", StatusCode: code}
}
