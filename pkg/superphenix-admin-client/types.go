// Package adminclient holds the contract of the Superphenix API admin endpoints that create the
// organizations and projects declared by the operator's Organization and Project resources, and
// a client for them. The API serves these types, the operator consumes them.
package adminclient

// Organization is an organization as returned by the admin endpoints.
type Organization struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OwnerID string `json:"ownerId"`
}

// CreateOrganizationRequest is the body of the organization creation.
type CreateOrganizationRequest struct {
	// Name is the initial name of the organization; the API owns it afterwards.
	Name string `json:"name" validate:"required,max=63"`
	// OwnerID is the id of an existing user.
	OwnerID string `json:"ownerId" validate:"required,uuid"`
}

// Project is a project as returned by the admin endpoints.
type Project struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organizationId"`
	Name           string `json:"name"`
}

// CreateProjectRequest is the body of the project creation.
type CreateProjectRequest struct {
	// Name is the initial name of the project; the API owns it afterwards.
	Name string `json:"name" validate:"required,max=63"`
}

// User is a user as returned by the admin endpoints.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// Platform is what the platform provides to a project's GitOps resources: its availability zones
// and, in each of them, the products it can deploy. The operator passes it to the sfs-gitops chart.
type Platform struct {
	// Namespace is the namespace of the project's Applications.
	Namespace string `json:"namespace"`
	// AppProject is the Argo CD project of the project's Applications.
	AppProject        string             `json:"appProject"`
	AvailabilityZones []AvailabilityZone `json:"availabilityZones"`
}

// AvailabilityZone is an availability zone of the platform.
type AvailabilityZone struct {
	// Name is the code of the zone, the location of the resources deployed in it.
	Name string `json:"name"`
	// Destination is the Argo CD cluster the zone's resources are deployed to.
	Destination string `json:"destination"`
	// StorageClassMapping maps the storage class names users write to the zone's storage classes.
	StorageClassMapping map[string]string `json:"storageClassMapping,omitempty"`
	// DeviceMapping maps the GPU class names users write to the zone's KubeVirt devices.
	DeviceMapping map[string]string `json:"deviceMapping,omitempty"`
	// Products are the products available in the zone, keyed by their sfs-gitops values key
	// (ProductKubernetes, ProductBackups, ProductIaaS).
	Products map[string]Product `json:"products"`
}

// Keys of the products in AvailabilityZone.Products.
const (
	ProductKubernetes = "kubernetes"
	ProductBackups    = "backups"
	ProductIaaS       = "iaas"
)

// Product is how a product is deployed in an availability zone.
type Product struct {
	// Chart is the chart deploying the product.
	Chart *Chart `json:"chart,omitempty"`
	// KubeVersions, for Kubernetes, are the versions users can deploy, with the chart deploying
	// each of them when it is not Chart.
	KubeVersions map[string]KubeVersion `json:"kubeVersions,omitempty"`
	// Values are passed to the chart, and take precedence over the values users write.
	Values map[string]any `json:"values,omitempty"`
}

// KubeVersion is a Kubernetes version users can deploy.
type KubeVersion struct {
	Chart *Chart `json:"chart,omitempty"`
}

// Chart locates a Helm chart, like an Argo CD Application source.
type Chart struct {
	RepoURL        string `json:"repoURL"`
	Chart          string `json:"chart,omitempty"`
	Path           string `json:"path,omitempty"`
	TargetRevision string `json:"targetRevision"`
}

// SecretHeader is the header holding the admin secret.
const SecretHeader = "Secret"

// Paths of the admin endpoints, relative to the admin server root.
const (
	PingPath         = "/admin/ping"
	OrganizationPath = "/admin/organization/%s"
	ProjectPath      = "/admin/organization/%s/project/%s"
	// PlatformPath returns the Platform of a project.
	PlatformPath = ProjectPath + "/platform"
	// ArgoCDPath ensures the Argo CD namespace and AppProject of a project exist.
	ArgoCDPath = ProjectPath + "/argocd"
	UserPath   = "/admin/user"
)
