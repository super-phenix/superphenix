package organization

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/argo"
	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/azversion"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	crudProject "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/project"
	argokaas "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/argo-app/kaas"
	httpError "github.com/super-phenix/superphenix/pkg/utils/error"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"

	"github.com/google/uuid"
)

// ArgoCD is the part of the Argo CD adapter the platform endpoints use.
type ArgoCD interface {
	EnsureProject(ctx context.Context, orgaId, projectId string) error
	Namespace(projectId string) string
}

// KaaSConfigFetcher returns the KaaS configuration (storage and GPU classes) of an AZ for a project.
type KaaSConfigFetcher func(ctx context.Context, az config.AZConfig, orgaId, projectId string) (argokaas.KaaSConfig, error)

// Option configures the dependencies of the platform endpoints.
type Option func(*Service)

// WithArgoCD sets the Argo CD adapter. Without it, the platform endpoints answer 503.
func WithArgoCD(a ArgoCD) Option { return func(s *Service) { s.argo = a } }

// WithAZVersions sets the resolver of the SPX version of the AZs, which selects their KaaS profile.
func WithAZVersions(r azversion.Resolver) Option { return func(s *Service) { s.versions = r } }

// WithKaaSConfig sets how the KaaS configuration of an AZ is fetched.
func WithKaaSConfig(f KaaSConfigFetcher) Option { return func(s *Service) { s.kaasConfig = f } }

// GetPlatform returns what the platform provides to the GitOps resources of a project: its
// availability zones and the products each of them deploys, computed like the API does for the
// resources it creates.
//
//	@Summary		Get the platform of a Project
//	@Description	Availability zones, and charts and enforced values of each product, for the GitOps resources of a Project
//	@Tags			Admin endpoint, Project
//	@Produce		json
//	@Param			orgaId		path		string	true	"Organization ID"
//	@Param			projectId	path		string	true	"Project ID"
//	@Success		200			{object}	adminclient.Platform	"Platform"
//	@Failure		400
//	@Failure		404			"No such project in this organization"
//	@Failure		500
//	@Failure		502			"An availability zone did not answer"
//	@Failure		503			"Argo CD is not configured"
//	@Router			/admin/organization/{orgaId}/project/{projectId}/platform [get]
func (h *Service) GetPlatform(w http.ResponseWriter, r *http.Request) {
	orgaId, projectId, ok := h.findProject(w, r)
	if !ok {
		return
	}
	log := logger.GetLogger(r.Context())

	platform := adminclient.Platform{
		Namespace:         h.argo.Namespace(projectId.String()),
		AppProject:        argo.AppProjectName(projectId.String()),
		AvailabilityZones: []adminclient.AvailabilityZone{},
	}
	for _, az := range h.zones(orgaId.String()) {
		zone, err := h.zone(r.Context(), az, orgaId.String(), projectId.String())
		if err != nil {
			log.Error().Err(err).Str("az", az.Code).Msg("Cannot compute the platform of the AZ")
			httpError.Http(w, r, http.StatusBadGateway).Str("az", az.Code).Msg("Cannot reach the availability zone")
			return
		}
		platform.AvailabilityZones = append(platform.AvailabilityZones, zone)
	}
	writeJSON(w, http.StatusOK, platform)
}

// EnsureArgoCD creates the Argo CD namespace and AppProject of a project, where its Applications
// live, or reconciles the spec of an existing AppProject.
//
//	@Summary		Ensure the Argo CD project of a Project
//	@Description	Create the namespace and AppProject of a Project, or reconcile them
//	@Tags			Admin endpoint, Project
//	@Param			orgaId		path	string	true	"Organization ID"
//	@Param			projectId	path	string	true	"Project ID"
//	@Success		204
//	@Failure		400
//	@Failure		404	"No such project in this organization"
//	@Failure		500
//	@Failure		503	"Argo CD is not configured"
//	@Router			/admin/organization/{orgaId}/project/{projectId}/argocd [put]
func (h *Service) EnsureArgoCD(w http.ResponseWriter, r *http.Request) {
	orgaId, projectId, ok := h.findProject(w, r)
	if !ok {
		return
	}
	if err := h.argo.EnsureProject(r.Context(), orgaId.String(), projectId.String()); err != nil {
		log := logger.GetLogger(r.Context())
		log.Error().Err(err).Str("projectId", projectId.String()).Msg("Failed to ensure the Argo CD project")
		httpError.Http(w, r, http.StatusInternalServerError).Msg(http.StatusText(http.StatusInternalServerError))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// findProject parses the ids of the path and checks that the project belongs to the organization.
func (h *Service) findProject(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, bool) {
	if h.argo == nil || h.versions == nil || h.kaasConfig == nil {
		httpError.Http(w, r, http.StatusServiceUnavailable).Msg("Argo CD is not configured")
		return uuid.Nil, uuid.Nil, false
	}
	orgaId, ok := parseID(w, r, "orgaId")
	if !ok {
		return uuid.Nil, uuid.Nil, false
	}
	projectId, ok := parseID(w, r, "projectId")
	if !ok {
		return uuid.Nil, uuid.Nil, false
	}
	if _, err := crudProject.FindByIdAndOrgaId(projectId, orgaId); err != nil {
		writeFindError(w, r, err, "project")
		return uuid.Nil, uuid.Nil, false
	}
	return orgaId, projectId, true
}

// zones returns the AZs available to an organization, sorted by code.
func (h *Service) zones(orgaId string) []config.AZConfig {
	var zones []config.AZConfig
	for _, az := range h.cfg.AZs {
		if len(az.Whitelist) == 0 || slices.Contains(az.Whitelist, orgaId) {
			zones = append(zones, az)
		}
	}
	slices.SortFunc(zones, func(a, b config.AZConfig) int { return strings.Compare(a.Code, b.Code) })
	return zones
}

// zone computes the platform of one AZ.
func (h *Service) zone(ctx context.Context, az config.AZConfig, orgaId, projectId string) (adminclient.AvailabilityZone, error) {
	kaasConfig, err := h.kaasConfig(ctx, az, orgaId, projectId)
	if err != nil {
		return adminclient.AvailabilityZone{}, err
	}
	zone := adminclient.AvailabilityZone{
		Name:        az.Code,
		Destination: az.Destination,
		Products:    map[string]adminclient.Product{},
	}
	for _, class := range kaasConfig.StorageClasses {
		if zone.StorageClassMapping == nil {
			zone.StorageClassMapping = map[string]string{}
		}
		zone.StorageClassMapping[class.Shortname] = class.Fullname
	}
	for _, class := range kaasConfig.GpuClasses {
		if zone.DeviceMapping == nil {
			zone.DeviceMapping = map[string]string{}
		}
		zone.DeviceMapping[class.Name] = class.DeviceName
	}

	products := h.cfg.ProductsConfig.ArgoApp
	version, err := h.versions.Version(ctx, az)
	if err != nil {
		return adminclient.AvailabilityZone{}, err
	}
	profile, err := products.Kubernetes.Versions.For(version)
	switch {
	case err == nil:
		kubernetes := adminclient.Product{
			Chart:        toChart(profile.Repo),
			KubeVersions: map[string]adminclient.KubeVersion{},
		}
		for _, v := range profile.KubeVersions {
			var kubeVersion adminclient.KubeVersion
			if v.Repo != nil {
				kubeVersion.Chart = toChart(*v.Repo)
			}
			kubernetes.KubeVersions[v.Version] = kubeVersion
		}
		if domains := products.Kubernetes.AzDomains; len(domains) > 0 {
			kubernetes.Values = map[string]any{"azDomains": domains}
		}
		zone.Products[adminclient.ProductKubernetes] = kubernetes
	case !errors.Is(err, config.ErrNoVersionProfile):
		return adminclient.AvailabilityZone{}, err
	}

	if chart := toChart(products.Backup.Repo); chart != nil {
		zone.Products[adminclient.ProductBackups] = adminclient.Product{Chart: chart}
	}
	if chart := toChart(products.IaaS.Repo); chart != nil {
		zone.Products[adminclient.ProductIaaS] = adminclient.Product{Chart: chart}
	}
	return zone, nil
}

// toChart returns the chart of a configured repo, or nil when it is not configured.
func toChart(repo config.RepoArgoAppConfig) *adminclient.Chart {
	if repo.RepoURL == "" || repo.TargetRevision == "" {
		return nil
	}
	return &adminclient.Chart{RepoURL: repo.RepoURL, Chart: repo.Chart, Path: repo.Path, TargetRevision: repo.TargetRevision}
}
