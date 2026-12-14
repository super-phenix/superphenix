package organization

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	argokaas "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/argo-app/kaas"
	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

type fakeArgoCD struct {
	ensured []string
	err     error
}

func (f *fakeArgoCD) EnsureProject(_ context.Context, orgaId, projectId string) error {
	f.ensured = append(f.ensured, orgaId+"/"+projectId)
	return f.err
}

func (f *fakeArgoCD) Namespace(projectId string) string { return "spx-" + projectId }

type fakeVersions map[string]string

func (f fakeVersions) Version(_ context.Context, az config.AZConfig) (string, error) {
	version, ok := f[az.Code]
	if !ok {
		return "", errors.New("unknown version")
	}
	return version, nil
}

func platformConfig(orgID uuid.UUID) *config.Config {
	cfg := &config.Config{}
	cfg.AZs = map[string]config.AZConfig{
		"az2":     {Code: "az2", Destination: "cluster-2"},
		"az1":     {Code: "az1", Destination: "cluster-1"},
		"private": {Code: "private", Destination: "cluster-3", Whitelist: []string{uuid.NewString()}},
		"mine":    {Code: "mine", Destination: "cluster-4", Whitelist: []string{orgID.String()}},
	}
	legacy := config.RepoArgoAppConfig{RepoURL: "harbor", Chart: "sfs-kaas", TargetRevision: "1.0.15"}
	cfg.ProductsConfig.ArgoApp.Kubernetes.Versions = config.VersionedProfiles[config.KaasVersionProfile]{
		"0.12.0": {
			Repo:         config.RepoArgoAppConfig{RepoURL: "ghcr", Chart: "sfs-kaas", TargetRevision: "0.12.0"},
			KubeVersions: []config.KubeVersionConfig{{Version: "v1.35.5"}, {Version: "v1.34.0", Repo: &legacy}},
		},
	}
	cfg.ProductsConfig.ArgoApp.Kubernetes.AzDomains = map[string]any{"az1": map[string]any{"internal": "i"}}
	cfg.ProductsConfig.ArgoApp.Backup.Repo = config.RepoArgoAppConfig{RepoURL: "ghcr", Chart: "sfs-baas", TargetRevision: "0.2.2"}
	return cfg
}

func kaasConfig(_ context.Context, az config.AZConfig, _, _ string) (argokaas.KaaSConfig, error) {
	if az.Code == "down" {
		return argokaas.KaaSConfig{}, errors.New("unreachable")
	}
	return argokaas.KaaSConfig{
		StorageClasses: []argokaas.ClassMapping{{Shortname: "standard", Fullname: az.Code + "-rbd"}},
		GpuClasses:     []argokaas.GpuClassMapping{{Name: "a100", DeviceName: "nvidia.com/A100"}},
	}, nil
}

func platformRouter(cfg *config.Config, argo ArgoCD, versions fakeVersions) chi.Router {
	svc := New(cfg, WithArgoCD(argo), WithAZVersions(versions), WithKaaSConfig(kaasConfig))
	r := chi.NewRouter()
	r.Get("/organization/{orgaId}/project/{projectId}/platform", svc.GetPlatform)
	r.Put("/organization/{orgaId}/project/{projectId}/argocd", svc.EnsureArgoCD)
	return r
}

func expectProject(mock sqlmock.Sqlmock, orgID, projectID uuid.UUID) {
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "projects" WHERE (id = $1 AND orga_id = $2)`)).
		WithArgs(projectID, orgID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "orga_id", "name"}).AddRow(projectID, orgID, "web"))
}

func TestGetPlatform(t *testing.T) {
	orgID, projectID := uuid.New(), uuid.New()
	target := "/organization/" + orgID.String() + "/project/" + projectID.String() + "/platform"
	versions := fakeVersions{"az1": "0.12.0", "az2": "0.11.0", "mine": "0.12.3"}

	t.Run("zones and products", func(t *testing.T) {
		mock := setupMockDB(t)
		expectProject(mock, orgID, projectID)

		rr := httptest.NewRecorder()
		platformRouter(platformConfig(orgID), &fakeArgoCD{}, versions).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, target, nil))
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

		var got adminclient.Platform
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got))
		assert.Equal(t, "spx-"+projectID.String(), got.Namespace)
		assert.Equal(t, "spx-"+projectID.String(), got.AppProject)

		// Sorted, without the AZ whitelisting another organization.
		names := make([]string, 0, len(got.AvailabilityZones))
		for _, zone := range got.AvailabilityZones {
			names = append(names, zone.Name)
		}
		require.Equal(t, []string{"az1", "az2", "mine"}, names)

		az1 := got.AvailabilityZones[0]
		assert.Equal(t, "cluster-1", az1.Destination)
		assert.Equal(t, map[string]string{"standard": "az1-rbd"}, az1.StorageClassMapping)
		assert.Equal(t, map[string]string{"a100": "nvidia.com/A100"}, az1.DeviceMapping)
		kubernetes := az1.Products[adminclient.ProductKubernetes]
		assert.Equal(t, &adminclient.Chart{RepoURL: "ghcr", Chart: "sfs-kaas", TargetRevision: "0.12.0"}, kubernetes.Chart)
		assert.Equal(t, map[string]adminclient.KubeVersion{
			"v1.35.5": {},
			"v1.34.0": {Chart: &adminclient.Chart{RepoURL: "harbor", Chart: "sfs-kaas", TargetRevision: "1.0.15"}},
		}, kubernetes.KubeVersions)
		assert.Equal(t, map[string]any{"azDomains": map[string]any{"az1": map[string]any{"internal": "i"}}}, kubernetes.Values)
		assert.Equal(t, "sfs-baas", az1.Products[adminclient.ProductBackups].Chart.Chart)
		assert.NotContains(t, az1.Products, adminclient.ProductIaaS, "IaaS is not configured")

		// No KaaS profile for SPX 0.11.0: the product is not offered there.
		assert.NotContains(t, got.AvailabilityZones[1].Products, adminclient.ProductKubernetes)
		assert.Contains(t, got.AvailabilityZones[1].Products, adminclient.ProductBackups)
	})

	t.Run("unreachable zone", func(t *testing.T) {
		mock := setupMockDB(t)
		expectProject(mock, orgID, projectID)
		cfg := platformConfig(orgID)
		cfg.AZs["down"] = config.AZConfig{Code: "down"}

		rr := httptest.NewRecorder()
		platformRouter(cfg, &fakeArgoCD{}, versions).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, target, nil))
		assert.Equal(t, http.StatusBadGateway, rr.Code)
	})

	t.Run("unknown zone version", func(t *testing.T) {
		mock := setupMockDB(t)
		expectProject(mock, orgID, projectID)

		rr := httptest.NewRecorder()
		platformRouter(platformConfig(orgID), &fakeArgoCD{}, fakeVersions{"az1": "0.12.0"}).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, target, nil))
		assert.Equal(t, http.StatusBadGateway, rr.Code)
	})

	t.Run("project of another organization", func(t *testing.T) {
		mock := setupMockDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(`FROM "projects"`)).WillReturnRows(sqlmock.NewRows([]string{"id"}))

		rr := httptest.NewRecorder()
		platformRouter(platformConfig(orgID), &fakeArgoCD{}, versions).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, target, nil))
		assert.Equal(t, http.StatusNotFound, rr.Code)
	})
}

func TestEnsureArgoCD(t *testing.T) {
	orgID, projectID := uuid.New(), uuid.New()
	target := "/organization/" + orgID.String() + "/project/" + projectID.String() + "/argocd"

	t.Run("ensured", func(t *testing.T) {
		mock := setupMockDB(t)
		expectProject(mock, orgID, projectID)
		argo := &fakeArgoCD{}

		rr := httptest.NewRecorder()
		platformRouter(platformConfig(orgID), argo, nil).ServeHTTP(rr, httptest.NewRequest(http.MethodPut, target, nil))
		assert.Equal(t, http.StatusNoContent, rr.Code)
		assert.Equal(t, []string{orgID.String() + "/" + projectID.String()}, argo.ensured)
	})

	t.Run("failure", func(t *testing.T) {
		mock := setupMockDB(t)
		expectProject(mock, orgID, projectID)

		rr := httptest.NewRecorder()
		platformRouter(platformConfig(orgID), &fakeArgoCD{err: errors.New("boom")}, nil).ServeHTTP(rr, httptest.NewRequest(http.MethodPut, target, nil))
		assert.Equal(t, http.StatusInternalServerError, rr.Code)
	})
}

func TestPlatformEndpointsWithoutArgoCD(t *testing.T) {
	setupMockDB(t) // no query expected
	svc := New(&config.Config{})
	r := chi.NewRouter()
	r.Get("/organization/{orgaId}/project/{projectId}/platform", svc.GetPlatform)
	r.Put("/organization/{orgaId}/project/{projectId}/argocd", svc.EnsureArgoCD)
	base := "/organization/" + uuid.NewString() + "/project/" + uuid.NewString()
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodGet, base+"/platform", nil),
		httptest.NewRequest(http.MethodPut, base+"/argocd", nil),
	} {
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusServiceUnavailable, rr.Code, req.URL.Path)
	}
}
