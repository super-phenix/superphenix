package server

import (
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/router"
	adminBilling "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/admin/billing"
	adminExplore "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/admin/explore"
	adminPermission "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/admin/permission"
	adminQuota "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/admin/quota"
	apiToken "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/auth/apitoken"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/auth/session"
	argoApp "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/argo-app"
	baasctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/baas"
	bucketctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/bucket"
	dbaasctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/dbaas"
	diskctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/disk"
	eipctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/eip"
	instancectrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/instance"
	kaasctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/kaas"
	loadbalancerctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/loadbalancer"
	metadatactrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/metadata"
	securitygroupctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/securitygroup"
	snapshotctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/snapshot"
	sshctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/ssh"
	subnetctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/subnet"
	summaryctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/summary"
	vmsnapshotctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/vmsnapshot"
	vpcctrl "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/vpc"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/health"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/auditlog"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/group"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/membership"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/organization"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/permission"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/iam/user"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/project/project"
	quotaService "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/quota"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/region/az"

	"github.com/rs/zerolog/log"
)

// RegisterFunc registers one service's routes on reg. Every service's ProvideService
// has exactly this signature, so it is assigned directly (no adapter).
type RegisterFunc func(cfg *config.Config, reg *router.Registry)

// Providers holds one RegisterFunc per service. To swap an implementation, start from
// DefaultProviders() and reassign the field for that service before calling
// InitializeServerWith/InitializeAdminServerWith — the per-service equivalent of a DI bind.
// To add modules, append them to the Extra lists.
type Providers struct {
	// public
	Organization  RegisterFunc
	Session       RegisterFunc
	APIToken      RegisterFunc
	AZ            RegisterFunc
	User          RegisterFunc
	Group         RegisterFunc
	IAM           RegisterFunc
	Permission    RegisterFunc
	Project       RegisterFunc
	AuditLog      RegisterFunc
	Instance      RegisterFunc
	VmSnapshot    RegisterFunc
	Disk          RegisterFunc
	Bucket        RegisterFunc
	Snapshot      RegisterFunc
	BaaS          RegisterFunc
	VPC           RegisterFunc
	Subnet        RegisterFunc
	Eip           RegisterFunc
	LoadBalancer  RegisterFunc
	SecurityGroup RegisterFunc
	SSH           RegisterFunc
	KaaS          RegisterFunc
	DBaaS         RegisterFunc
	Metadata      RegisterFunc
	Summary       RegisterFunc
	Quota         RegisterFunc
	Argo          RegisterFunc

	// admin
	AdminPermission RegisterFunc
	AdminBilling    RegisterFunc
	AdminQuota      RegisterFunc
	AdminExplore    RegisterFunc

	// health
	Health RegisterFunc

	// ExtraPublic, ExtraAdmin and ExtraHealth are additional modules. They are registered after every module above,
	// so they can also override or remove those.
	ExtraPublic []RegisterFunc
	ExtraAdmin  []RegisterFunc
	ExtraHealth []RegisterFunc
}

// DefaultProviders returns the default service set.
func DefaultProviders() Providers {
	return Providers{
		Organization:  organization.ProvideService,
		Session:       session.ProvideService,
		APIToken:      apiToken.ProvideService,
		AZ:            az.ProvideService,
		User:          user.ProvideService,
		Group:         group.ProvideService,
		IAM:           membership.ProvideService,
		Permission:    permission.ProvideService,
		Project:       project.ProvideService,
		AuditLog:      auditlog.ProvideService,
		Instance:      instancectrl.ProvideService,
		VmSnapshot:    vmsnapshotctrl.ProvideService,
		Disk:          diskctrl.ProvideService,
		Bucket:        bucketctrl.ProvideService,
		Snapshot:      snapshotctrl.ProvideService,
		BaaS:          baasctrl.ProvideService,
		VPC:           vpcctrl.ProvideService,
		Subnet:        subnetctrl.ProvideService,
		Eip:           eipctrl.ProvideService,
		LoadBalancer:  loadbalancerctrl.ProvideService,
		SecurityGroup: securitygroupctrl.ProvideService,
		SSH:           sshctrl.ProvideService,
		KaaS:          kaasctrl.ProvideService,
		DBaaS:         dbaasctrl.ProvideService,
		Metadata:      metadatactrl.ProvideService,
		Summary:       summaryctrl.ProvideService,
		Quota:         quotaService.ProvideService,
		Argo:          argoApp.ProvideService,

		AdminPermission: adminPermission.ProvideService,
		AdminBilling:    adminBilling.ProvideService,
		AdminQuota:      adminQuota.ProvideService,
		AdminExplore:    adminExplore.ProvideService,

		Health: health.ProvideService,
	}
}

// registerPublic registers every public service on reg, in a fixed order. A nil
// field is skipped, so a caller can drop a service by zeroing its slot.
func (p Providers) registerPublic(cfg *config.Config, reg *router.Registry) {
	for _, register := range append([]RegisterFunc{
		p.Organization, p.Session, p.APIToken, p.AZ, p.User, p.Group, p.IAM,
		p.Permission, p.Project, p.AuditLog,
		p.Instance, p.VmSnapshot, p.Disk, p.Bucket, p.Snapshot, p.BaaS, p.VPC, p.Subnet,
		p.Eip, p.LoadBalancer, p.SecurityGroup, p.SSH, p.KaaS, p.DBaaS, p.Metadata, p.Summary, p.Quota, p.Argo,
	}, p.ExtraPublic...) {
		if register == nil {
			log.Debug().Msg("server: skipping nil public provider")
			continue
		}
		register(cfg, reg)
	}
}

// registerAdmin registers every admin service on reg, in a fixed order. A nil
// field is skipped, so a caller can drop a service by zeroing its slot.
func (p Providers) registerAdmin(cfg *config.Config, reg *router.Registry) {
	for _, register := range append([]RegisterFunc{
		p.AdminPermission, p.AdminBilling, p.AdminQuota, p.AdminExplore,
	}, p.ExtraAdmin...) {
		if register == nil {
			log.Debug().Msg("server: skipping nil admin provider")
			continue
		}
		register(cfg, reg)
	}
}

// registerHealth registers every health service on reg, in a fixed order. A nil
// field is skipped, so a caller can drop a service by zeroing its slot.
func (p Providers) registerHealth(cfg *config.Config, reg *router.Registry) {
	for _, register := range append([]RegisterFunc{
		p.Health,
	}, p.ExtraHealth...) {
		if register == nil {
			log.Debug().Msg("server: skipping nil health provider")
			continue
		}
		register(cfg, reg)
	}
}
