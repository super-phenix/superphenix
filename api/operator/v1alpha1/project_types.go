package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// ConditionTypeBound represents whether the resource is bound to a record in the Superphenix Database.
	ConditionTypeBound = "Bound"

	// ReasonBoundFound is used when the resource is found in the Superphenix Database.
	ReasonBoundFound = "Found"
	// ReasonBoundNotFound is used when the organization or project does not exist in Superphenix:
	// the operator does not create it.
	ReasonBoundNotFound = "NotFound"
	// ReasonBoundFailed is used when the resource binding fails.
	ReasonBoundFailed = "Failed"
	// ReasonAPIUnavailable is used when the Superphenix API cannot be reached or is not configured.
	ReasonAPIUnavailable = "APIUnavailable"
	// ReasonAPIError is used when the Superphenix API answers with an unexpected error.
	ReasonAPIError = "APIError"
	// ReasonOrganizationNotFound is used when the Project's Organization resource does not exist.
	ReasonOrganizationNotFound = "OrganizationNotFound"
	// ReasonOrganizationNotBound is used when the Project's Organization is not bound.
	ReasonOrganizationNotBound = "OrganizationNotBound"

	// ConditionTypeAvailabilityZonesReady represents whether the availability zones are valid and ready.
	ConditionTypeAvailabilityZonesReady = "AvailabilityZonesReady"

	// ReasonAvailabilityZonesValid is used when all availability zones are valid.
	ReasonAvailabilityZonesValid = "Valid"
	// ReasonAvailabilityZonesInvalid is used when one or more availability zones are invalid.
	ReasonAvailabilityZonesInvalid = "Invalid"

	// ConditionTypeGitOpsReady represents whether the project's GitOps ArgoCD Application
	// (and its values repository Secret, if any) is created and up to date.
	ConditionTypeGitOpsReady = "GitOpsReady"

	// ReasonGitOpsReconciled is used when the GitOps Application and repository Secret are reconciled.
	ReasonGitOpsReconciled = "Reconciled"
	// ReasonGitOpsProjectNotBound is used when GitOps is skipped because the project is not bound.
	ReasonGitOpsProjectNotBound = "ProjectNotBound"
	// ReasonGitOpsProjectDeleting is used when the project is being deleted.
	ReasonGitOpsProjectDeleting = "ProjectDeleting"
	// ReasonOrganizationFetchFailed is used when the project's Organization cannot be read.
	//
	// Deprecated: no longer set; Organization read errors are retried without a status update.
	ReasonOrganizationFetchFailed = "OrganizationFetchFailed"
	// ReasonNamespaceReconcileFailed is used when the project namespace reconciliation fails.
	ReasonNamespaceReconcileFailed = "NamespaceReconcileFailed"
	// ReasonRepositorySecretReconcileFailed is used when the values repository Secret reconciliation fails.
	ReasonRepositorySecretReconcileFailed = "RepositorySecretReconcileFailed"
	// ReasonHelmValuesFailed is used when the GitOps Application Helm values cannot be built.
	ReasonHelmValuesFailed = "HelmValuesFailed"
	// ReasonPlatformUnavailable means the Superphenix API did not provide the platform of the project
	// (its availability zones and products).
	ReasonPlatformUnavailable = "PlatformUnavailable"
	// ReasonApplicationReconcileFailed (shared with Cluster) is used when the ArgoCD Application reconciliation fails.

	// ConditionTypeDeleting represents the progress of the deletion of a Project or a Cluster. Only set while the resource is being deleted.
	ConditionTypeDeleting = "Deleting"

	// ReasonWaitingForApplication is used while waiting for ArgoCD to delete the GitOps Application and its resources.
	ReasonWaitingForApplication = "WaitingForApplication"
	// ReasonApplicationDeletionFailed is used when the GitOps Application cannot be read or deleted.
	ReasonApplicationDeletionFailed = "ApplicationDeletionFailed"
	// ReasonWaitingForRepositorySecret is used while waiting for the values repository Secret to disappear.
	ReasonWaitingForRepositorySecret = "WaitingForRepositorySecret"
	// ReasonRepositorySecretDeletionFailed is used when the values repository Secret cannot be read or deleted.
	ReasonRepositorySecretDeletionFailed = "RepositorySecretDeletionFailed"
)

// ProjectSpec defines the desired state of Project.
// Projects are bound to projects of Superphenix, created through the Superphenix API or console:
// the operator never creates them.
type ProjectSpec struct {
	// ProjectID is the Superphenix project UUID.
	// It must be a valid UUIDv4 and is immutable once set.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="projectID is immutable"
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`
	ProjectID string `json:"projectID"`

	// Name allows overriding the name of the project in the GitOps resources.
	// It must be a valid Kubernetes label value (RFC 1123/6399).
	// +optional
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$`
	Name string `json:"name,omitempty"`

	// OrganizationRef references the Organization resource this project belongs to.
	// +kubebuilder:validation:Required
	OrganizationRef OrganizationReference `json:"organizationRef"`

	// AvailabilityZones references the Cluster resources where this project can exist.
	// +optional
	AvailabilityZones []AvailabilityZoneReference `json:"availabilityZones,omitempty"`

	// GitOps defines the GitOps application configuration for this project.
	// +optional
	GitOps *ProjectGitOpsSpec `json:"gitops,omitempty"`
}

// ProjectGitOpsSpec defines the GitOps application overrides for a project.
type ProjectGitOpsSpec struct {
	// ManifestLocation defines where the GitOps manifests are located.
	// +optional
	ManifestLocation *ProjectManifestLocationSpec `json:"manifestLocation,omitempty"`

	// ValuesLocation defines the Git repository containing GitOps values.
	// +optional
	ValuesLocation *ProjectValuesLocationSpec `json:"valuesLocation,omitempty"`
}

// ProjectManifestLocationSpec defines the location of GitOps manifests.
type ProjectManifestLocationSpec struct {
	// RepoURL overrides the default repository URL.
	// +optional
	RepoURL string `json:"repoURL,omitempty"`

	// Chart overrides the default chart name, for a Helm or OCI repository.
	// +optional
	Chart string `json:"chart,omitempty"`

	// Path overrides the default path, for a Git repository.
	// +optional
	Path string `json:"path,omitempty"`

	// TargetRevision overrides the default target revision.
	// +optional
	TargetRevision string `json:"targetRevision,omitempty"`
}

// ProjectValuesLocationSpec defines the Git repository for GitOps values.
type ProjectValuesLocationSpec struct {
	// RepoURL overrides the default repository URL for values.
	// +optional
	RepoURL string `json:"repoURL,omitempty"`

	// TargetRevision overrides the default target revision for values.
	// +optional
	TargetRevision string `json:"targetRevision,omitempty"`

	// Credentials defines the Git credentials for the values repository.
	// +optional
	Credentials *ProjectGitCredentialsSpec `json:"credentials,omitempty"`
}

// ProjectGitCredentialsSpec defines the Git credentials for a repository.
type ProjectGitCredentialsSpec struct {
	// Username for Git authentication.
	// +optional
	Username string `json:"username,omitempty"`

	// Password for Git authentication.
	// +optional
	Password string `json:"password,omitempty"`

	// Insecure allows connecting to an insecure Git repository.
	// +optional
	Insecure bool `json:"insecure,omitempty"`

	// ForceHttpBasicAuth forces HTTP Basic Auth.
	// +optional
	ForceHttpBasicAuth bool `json:"forceHttpBasicAuth,omitempty"`

	// EnableLfs enables Git LFS.
	// +optional
	EnableLfs bool `json:"enableLfs,omitempty"`

	// SshPrivateKey for SSH authentication.
	// +optional
	SshPrivateKey string `json:"sshPrivateKey,omitempty"`
}

// AvailabilityZoneReference defines a reference to a Cluster resource.
type AvailabilityZoneReference struct {
	// Name of the Cluster.
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// Namespace of the Cluster. If empty, the namespace of the Project is used.
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// OrganizationReference defines a reference to an Organization resource.
type OrganizationReference struct {
	// Name of the Organization.
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// Namespace of the Organization. If empty, the namespace of the Project is used.
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// ProjectStatus defines the observed state of Project.
type ProjectStatus struct {
	// Conditions represent the current state of the Project resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// ObservedGeneration reflects the generation of the most recently observed Project.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// AvailableZones lists the availability zones where the project is available.
	// +optional
	AvailableZones []AvailableZoneStatus `json:"availableZones,omitempty"`

	// AvailableAZsCount is the number of available availability zones.
	// +optional
	AvailableAZsCount int `json:"availableAZsCount,omitempty"`

	// DisplayName is the effective name of the project (either the override or the metadata name).
	// +optional
	DisplayName string `json:"displayName,omitempty"`
}

// AvailableZoneStatus defines the status of an availability zone.
type AvailableZoneStatus struct {
	// Name is the minimized name (region-az).
	Name string `json:"name"`
	// ClusterName is the full name of the cluster.
	ClusterName string `json:"clusterName"`
	// Destination is the Argo CD cluster of the zone: the cluster name, or "in-cluster" for a
	// cluster in Local connection mode. The Superphenix API identifies its availability zones by it.
	// +optional
	Destination string `json:"destination,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="Organization",type=string,JSONPath=`.spec.organizationRef.name`
// +kubebuilder:printcolumn:name="ProjectID",type=string,JSONPath=`.spec.projectID`
// +kubebuilder:printcolumn:name="Display Name",type=string,JSONPath=`.status.displayName`
// +kubebuilder:printcolumn:name="Bound",type=string,JSONPath=`.status.conditions[?(@.type=="Bound")].status`
// +kubebuilder:printcolumn:name="GitOps",type=string,JSONPath=`.status.conditions[?(@.type=="GitOpsReady")].reason`
// +kubebuilder:printcolumn:name="Available AZs",type=integer,JSONPath=`.status.availableAZsCount`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// The name is used in the GitOps resources: it must be an RFC 1123 label.
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="metadata.name must be an RFC 1123 label: at most 63 lowercase alphanumeric characters or '-', starting and ending with an alphanumeric character"

// Project represents a Superphenix project onboarded via GitOps.
type Project struct {
	metav1.TypeMeta `json:",inline"`

	// Metadata is a standard object metadata.
	// +required
	metav1.ObjectMeta `json:"metadata"`

	// Spec defines the desired state of Project.
	// +required
	Spec ProjectSpec `json:"spec"`

	// Status defines the observed state of Project.
	// +optional
	Status ProjectStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ProjectList contains a list of Project.
type ProjectList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Project `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Project{}, &ProjectList{})
}
