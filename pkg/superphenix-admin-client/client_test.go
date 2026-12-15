package adminclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newServer(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", "s3cret")
}

func TestClientSendsSecretAndDecodes(t *testing.T) {
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(SecretHeader) != "s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/admin/organization/o1/project/p1" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(Project{ID: "p1", OrganizationID: "o1", Name: "web"})
	})

	p, err := c.GetProject(context.Background(), "o1", "p1")
	if err != nil {
		t.Fatal(err)
	}
	if *p != (Project{ID: "p1", OrganizationID: "o1", Name: "web"}) {
		t.Fatalf("unexpected project %+v", p)
	}
}

func TestClientMapsErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{
		{http.StatusNotFound, ErrNotFound},
		{http.StatusUnauthorized, ErrUnauthorized},
	} {
		c := newServer(t, func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "nope", tc.status)
		})
		_, err := c.GetOrganization(context.Background(), "o1")
		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: got %v, want %v", tc.status, err, tc.want)
		}
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status || apiErr.Body != "nope" {
			t.Errorf("status %d: unexpected error %#v", tc.status, err)
		}
	}

	c := newServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	err := c.Ping(context.Background())
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("unexpected error %v", err)
	}
}

func TestGetPlatform(t *testing.T) {
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/admin/organization/o1/project/p1/platform" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.URL.Query()["destination"]; len(got) != 2 || got[0] != "in-cluster" || got[1] != "cluster-1" {
			t.Errorf("destinations = %v", got)
		}
		_ = json.NewEncoder(w).Encode(Platform{AvailabilityZones: []AvailabilityZone{{
			Name: "az1", Destination: "cluster-1",
			Products: map[string]Product{ProductBackups: {Chart: &Chart{RepoURL: "r", Chart: "sfs-baas", TargetRevision: "1"}}},
		}}})
	})

	platform, err := c.GetPlatform(context.Background(), "o1", "p1", "in-cluster", "cluster-1")
	if err != nil {
		t.Fatal(err)
	}
	if zone := platform.AvailabilityZones[0]; zone.Destination != "cluster-1" || zone.Products[ProductBackups].Chart.Chart != "sfs-baas" {
		t.Errorf("unexpected platform %+v", platform)
	}
}
