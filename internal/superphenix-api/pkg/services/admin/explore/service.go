// Package explore serves views of every organization, project and resource on the admin API.
package explore

import (
	"net/http"

	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/adminHttp/authentication"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/router"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/admin/superadmin"
)

// ModuleName is the registry key for the explore routes.
const ModuleName = "admin-explore"

// Mount is the prefix of the explore routes on the admin API.
const Mount = "/explore"

// notAudited is the reason given by every read route.
const notAudited = "read-only admin route"

// API is the overridable seam for the explore endpoints; the methods are the HTTP handlers.
type API interface {
	ListOrganizations(http.ResponseWriter, *http.Request)
	GetOrganization(http.ResponseWriter, *http.Request)
	ListProjects(http.ResponseWriter, *http.Request)
	GetProject(http.ResponseWriter, *http.Request)
	ListResources(http.ResponseWriter, *http.Request)
	GetResource(http.ResponseWriter, *http.Request)
}

// Service is the default implementation of API.
type Service struct{}

var _ API = (*Service)(nil)

// New constructs the default service. It has no side effects.
func New() *Service { return &Service{} }

// Routes are the explore routes of any API implementation, without mount nor authentication: whoever registers them
// must restrict them, they read every organization.
func Routes(s API) []router.Route {
	return []router.Route{
		router.Get("/organizations", s.ListOrganizations).NotAudited(notAudited),
		router.Get("/organizations/{"+paramOrganization+"}", s.GetOrganization).NotAudited(notAudited),
		router.Get("/projects", s.ListProjects).NotAudited(notAudited),
		router.Get("/projects/{"+paramProject+"}", s.GetProject).NotAudited(notAudited),
		router.Get("/resources", s.ListResources).NotAudited(notAudited),
		router.Get("/resources/{"+paramResource+"}", s.GetResource).NotAudited(notAudited),
	}
}

// Module builds the route module of the admin API for any API implementation, behind the admin secret.
func Module(cfg *config.Config, s API) router.Module {
	return router.Module{
		Name:        ModuleName,
		Mount:       Mount,
		Middlewares: []router.Middleware{authentication.SecretAuth(cfg.AdminHTTP.AuthSecret), superadmin.NoStore},
		Routes:      Routes(s),
	}
}

// ProvideService constructs the default service and registers its routes on reg.
func ProvideService(cfg *config.Config, reg *router.Registry) {
	reg.Register(Module(cfg, New()))
}
