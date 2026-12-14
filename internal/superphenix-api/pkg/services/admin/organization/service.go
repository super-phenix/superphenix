// Package organization serves the admin endpoints the Superphenix operator uses to create the
// organizations and projects declared by its Organization and Project resources.
package organization

import (
	"net/http"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/azversion"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/adminHttp/authentication"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/app"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/router"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/kaas"
)

// ModuleName is the registry key for the admin organization routes, so they can be overridden or
// removed.
const ModuleName = "admin-organization"

// API is the overridable seam for the admin organization endpoints; the methods are the HTTP
// handlers.
type API interface {
	GetOrganization(http.ResponseWriter, *http.Request)
	CreateOrganization(http.ResponseWriter, *http.Request)
	GetProject(http.ResponseWriter, *http.Request)
	CreateProject(http.ResponseWriter, *http.Request)
	GetPlatform(http.ResponseWriter, *http.Request)
	EnsureArgoCD(http.ResponseWriter, *http.Request)
	FindUser(http.ResponseWriter, *http.Request)
	Ping(http.ResponseWriter, *http.Request)
}

// Service is the default implementation of API.
type Service struct {
	cfg        *config.Config
	argo       ArgoCD
	versions   azversion.Resolver
	kaasConfig KaaSConfigFetcher
}

var _ API = (*Service)(nil)

// New constructs the default service. It has no side effects. The platform endpoints answer 503
// unless the options give them Argo CD, the AZ versions and the KaaS configuration.
func New(cfg *config.Config, opts ...Option) *Service {
	s := &Service{cfg: cfg}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Module builds the route module for any API implementation, mounted under "/admin" with the
// admin secret auth.
func Module(cfg *config.Config, s API) router.Module {
	return router.Module{
		Name:        ModuleName,
		Mount:       "/admin",
		Middlewares: []router.Middleware{authentication.SecretAuth(cfg.AdminHTTP.AuthSecret)},
		Routes: []router.Route{
			router.Get("/organization/{orgaId}", s.GetOrganization),
			router.Put("/organization/{orgaId}", s.CreateOrganization),
			router.Get("/organization/{orgaId}/project/{projectId}", s.GetProject),
			router.Put("/organization/{orgaId}/project/{projectId}", s.CreateProject),
			router.Get("/organization/{orgaId}/project/{projectId}/platform", s.GetPlatform),
			router.Put("/organization/{orgaId}/project/{projectId}/argocd", s.EnsureArgoCD),
			router.Get("/user", s.FindUser),
			router.Get("/ping", s.Ping),
		},
	}
}

// ProvideService constructs the default service and registers its routes on reg.
func ProvideService(cfg *config.Config, reg *router.Registry) {
	h := New(cfg,
		WithArgoCD(app.ProvideArgo(cfg)),
		WithAZVersions(app.ProvideAZVersionResolver(cfg)),
		WithKaaSConfig(kaas.GetKaaSConfig),
	)
	reg.Register(Module(cfg, h))
}
