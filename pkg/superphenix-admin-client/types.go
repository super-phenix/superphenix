// Package adminclient holds the contract of the Superphenix API admin endpoints the operator uses to
// bind its Organization and Project resources and to get the platform values of their GitOps
// resources, and a client for them. The API serves these types, the operator consumes them.
package adminclient

// Organization is an organization as returned by the admin endpoints.
type Organization struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OwnerID string `json:"ownerId"`
}

// Project is a project as returned by the admin endpoints.
type Project struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organizationId"`
	Name           string `json:"name"`
}

// Platform is what the platform provides to a project's GitOps resources: its availability zones
// and, in each of them, the products it can deploy. The operator passes it to the sfs-gitops chart.
type Platform struct {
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
	// Products are the products available in the zone, keyed by their key in the sfs-gitops
	// values (ProductKubernetes, ProductBackups, ProductIaaS...).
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
	// Versions, for a versioned product, are the versions users can deploy, with the chart
	// deploying each of them when it is not Chart. The field of a resource holding its version is
	// set by the sfs-gitops chart (kubeVersion for Kubernetes).
	Versions map[string]Version `json:"versions,omitempty"`
	// Values are passed to the chart, and take precedence over the values users write.
	Values map[string]any `json:"values,omitempty"`
	// ProtectedKeys are top-level keys of the chart values only the platform sets: they are removed
	// from the values users write.
	ProtectedKeys []string `json:"protectedKeys,omitempty"`
}

// Version is a version of a product users can deploy.
type Version struct {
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
	// PlatformPath returns the Platform of a project, restricted to the availability zones of the
	// DestinationParam query parameters (repeated) when there are some.
	PlatformPath     = ProjectPath + "/platform"
	DestinationParam = "destination"
)
