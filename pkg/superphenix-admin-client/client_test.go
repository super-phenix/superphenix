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
		if r.Method != http.MethodPut || r.URL.Path != "/admin/organization/o1/project/p1" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("missing content type")
		}
		var req CreateProjectRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name != "web" {
			t.Errorf("unexpected body %+v, %v", req, err)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(Project{ID: "p1", OrganizationID: "o1", Name: "web"})
	})

	p, err := c.CreateProject(context.Background(), "o1", "p1", CreateProjectRequest{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if *p != (Project{ID: "p1", OrganizationID: "o1", Name: "web"}) {
		t.Fatalf("unexpected project %+v", p)
	}
}

func TestClientEncodesEmail(t *testing.T) {
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("email"); got != "jane+ops@example.com" {
			t.Errorf("unexpected email %q", got)
		}
		_ = json.NewEncoder(w).Encode(User{ID: "u1", Email: "jane+ops@example.com"})
	})
	u, err := c.FindUserByEmail(context.Background(), "jane+ops@example.com")
	if err != nil || u.ID != "u1" {
		t.Fatalf("unexpected %+v, %v", u, err)
	}
}

func TestClientMapsErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{
		{http.StatusNotFound, ErrNotFound},
		{http.StatusConflict, ErrConflict},
		{http.StatusUnprocessableEntity, ErrOwnerNotFound},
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
	if err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) {
		t.Fatalf("unexpected error %v", err)
	}
}

func TestPlatformAndArgoCD(t *testing.T) {
	var argocd bool
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/admin/organization/o1/project/p1/platform":
			_ = json.NewEncoder(w).Encode(Platform{AvailabilityZones: []AvailabilityZone{{
				Name: "az1", Destination: "cluster-1",
				Products: map[string]Product{ProductBackups: {Chart: &Chart{RepoURL: "r", Chart: "sfs-baas", TargetRevision: "1"}}},
			}}})
		case r.Method == http.MethodPut && r.URL.Path == "/admin/organization/o1/project/p1/argocd":
			argocd = true
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	platform, err := c.GetPlatform(context.Background(), "o1", "p1")
	if err != nil {
		t.Fatal(err)
	}
	if zone := platform.AvailabilityZones[0]; zone.Destination != "cluster-1" || zone.Products[ProductBackups].Chart.Chart != "sfs-baas" {
		t.Errorf("unexpected platform %+v", platform)
	}
	if err := c.EnsureArgoCD(context.Background(), "o1", "p1"); err != nil || !argocd {
		t.Errorf("EnsureArgoCD: %v, called %v", err, argocd)
	}
}
