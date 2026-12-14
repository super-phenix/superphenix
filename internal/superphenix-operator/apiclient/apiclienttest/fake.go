// Package apiclienttest provides an in-memory apiclient.Provider for controller tests.
package apiclienttest

import (
	"context"
	"strings"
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
	users         map[string]adminclient.User
	zones         []adminclient.AvailabilityZone

	// Created records the ids of the organizations and projects created, in order.
	Created []string
	// ArgoCD records the "organization/project" ids of the projects whose Argo CD project was
	// ensured, in order.
	ArgoCD []string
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

// AddUser registers a user.
func (f *Fake) AddUser(u adminclient.User) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.users == nil {
		f.users = map[string]adminclient.User{}
	}
	f.users[u.ID] = u
}

// Organization returns the organization with the given id, if any.
func (f *Fake) Organization(id string) (adminclient.Organization, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.organizations[id]
	return o, ok
}

// Project returns the project with the given id, if any.
func (f *Fake) Project(id string) (adminclient.Project, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.projects[id]
	return p, ok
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

// CreateOrganization implements apiclient.Client.
func (f *Fake) CreateOrganization(_ context.Context, id string, req adminclient.CreateOrganizationRequest) (*adminclient.Organization, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if _, ok := f.organizations[id]; ok {
		return nil, status(409)
	}
	if _, ok := f.users[req.OwnerID]; !ok {
		return nil, status(422)
	}
	if f.organizations == nil {
		f.organizations = map[string]adminclient.Organization{}
	}
	o := adminclient.Organization{ID: id, Name: req.Name, OwnerID: req.OwnerID}
	f.organizations[id] = o
	f.Created = append(f.Created, id)
	return &o, nil
}

// GetProject implements apiclient.Client.
func (f *Fake) GetProject(_ context.Context, orgaID, projectID string) (*adminclient.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	p, ok := f.projects[projectID]
	if !ok || p.OrganizationID != orgaID {
		return nil, status(404)
	}
	return &p, nil
}

// CreateProject implements apiclient.Client.
func (f *Fake) CreateProject(_ context.Context, orgaID, projectID string, req adminclient.CreateProjectRequest) (*adminclient.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if _, ok := f.organizations[orgaID]; !ok {
		return nil, status(404)
	}
	if _, ok := f.projects[projectID]; ok {
		return nil, status(409)
	}
	if f.projects == nil {
		f.projects = map[string]adminclient.Project{}
	}
	p := adminclient.Project{ID: projectID, OrganizationID: orgaID, Name: req.Name}
	f.projects[projectID] = p
	f.Created = append(f.Created, projectID)
	return &p, nil
}

// FindUserByEmail implements apiclient.Client.
func (f *Fake) FindUserByEmail(_ context.Context, email string) (*adminclient.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	var found []adminclient.User
	for _, u := range f.users {
		if strings.EqualFold(u.Email, email) {
			found = append(found, u)
		}
	}
	switch len(found) {
	case 0:
		return nil, status(404)
	case 1:
		return &found[0], nil
	default:
		return nil, status(409)
	}
}

func status(code int) error {
	return &adminclient.Error{Method: "FAKE", Path: "/", StatusCode: code}
}

// SetAvailabilityZones sets the availability zones of the platform of every project.
func (f *Fake) SetAvailabilityZones(zones ...adminclient.AvailabilityZone) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.zones = zones
}

// GetPlatform implements apiclient.Client: the platform of an existing project has the zones set
// by SetAvailabilityZones, and the namespace and AppProject "spx-<project id>".
func (f *Fake) GetPlatform(_ context.Context, orgaID, projectID string) (*adminclient.Platform, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.findProject(orgaID, projectID); err != nil {
		return nil, err
	}
	return &adminclient.Platform{
		Namespace:         "spx-" + projectID,
		AppProject:        "spx-" + projectID,
		AvailabilityZones: append([]adminclient.AvailabilityZone{}, f.zones...),
	}, nil
}

// EnsureArgoCD implements apiclient.Client.
func (f *Fake) EnsureArgoCD(_ context.Context, orgaID, projectID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.findProject(orgaID, projectID); err != nil {
		return err
	}
	f.ArgoCD = append(f.ArgoCD, orgaID+"/"+projectID)
	return nil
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
