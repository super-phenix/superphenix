package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// ConditionTypeReachable represents the connectivity status to the remote cluster.
	ConditionTypeReachable = "Reachable"

	// ReasonConnectionSuccess is used when the connection to the remote cluster is successful.
	ReasonConnectionSuccess = "ConnectionSuccess"
	// ReasonConnectionFailed is used when the connection to the remote cluster fails.
	ReasonConnectionFailed = "ConnectionFailed"
	// ReasonSecretNotFound is used when the secret containing the connection credentials is not found.
	ReasonSecretNotFound = "SecretNotFound"
	// ReasonInvalidSecret is used when the secret containing the connection credentials is invalid.
	ReasonInvalidSecret = "InvalidSecret"
	// ReasonConnectionConfigError is used when the connection configuration is invalid or missing.
	ReasonConnectionConfigError = "ConnectionConfigError"

	// ReasonInvalidVersion is used when the requested version change is invalid.
	ReasonInvalidVersion = "InvalidVersion"

	// ConditionTypeCompatibleVersion represents the compatibility status of the cluster version with the management version.
	ConditionTypeCompatibleVersion = "CompatibleVersion"
	// ReasonCompatibleVersion is used when the cluster version is compatible with the management version.
	ReasonCompatibleVersion = "CompatibleVersion"
	// ReasonIncompatibleVersion is used when the cluster version is not supported by the management version.
	ReasonIncompatibleVersion = "IncompatibleVersion"

	// ConditionTypeArgoCDSynced represents the synchronization status of the cluster's ArgoCD Application.
	ConditionTypeArgoCDSynced = "ArgoCDSynced"
	// ReasonArgoCDSynced is used when the ArgoCD Application is synced.
	ReasonArgoCDSynced = "ArgoCDSynced"
	// ReasonArgoCDOutOfSync is used when the ArgoCD Application is out of sync.
	ReasonArgoCDOutOfSync = "ArgoCDOutOfSync"
	// ReasonArgoCDSyncFailed is used when the ArgoCD Application sync failed.
	ReasonArgoCDSyncFailed = "ArgoCDSyncFailed"
	// ReasonArgoCDUnknown is used when the ArgoCD Application status is unknown.
	ReasonArgoCDUnknown = "ArgoCDUnknown"
	// ReasonArgoCDSyncing is used when the ArgoCD Application is syncing.
	ReasonArgoCDSyncing = "ArgoCDSyncing"

	// ConditionTypeReady represents the status when the cluster is fully operational.
	ConditionTypeReady = "Ready"
	// ReasonReconcileSuccess is used when the cluster is fully reconciled.
	ReasonReconcileSuccess = "ReconcileSuccess"
	// ReasonHealthCheckFailed is used when the health check fails.
	ReasonHealthCheckFailed = "HealthCheckFailed"
	// ReasonApplicationReconcileFailed is used when the ArgoCD application reconciliation fails.
	ReasonApplicationReconcileFailed = "ApplicationReconcileFailed"
	// ReasonAppProjectReconcileFailed is used when the ArgoCD project reconciliation fails.
	ReasonAppProjectReconcileFailed = "AppProjectReconcileFailed"
	// ReasonTalosManagerFailed is used when the talos-manager Application, its removal, PXE setup or the
	// generated connection Secret fails.
	ReasonTalosManagerFailed = "TalosManagerFailed"

	// ConditionTypePaused represents the status when the cluster synchronization is paused.
	ConditionTypePaused = "Paused"
	// ReasonPaused is used when the cluster synchronization is paused.
	ReasonPaused = "Paused"
	// ReasonResumed is used when the cluster synchronization is resumed.
	ReasonResumed = "Resumed"

	// ReasonDeleting is used when the cluster is being deleted.
	ReasonDeleting = "Deleting"

	// ReasonDeletingApplications is set on the Deleting condition while the cluster's ArgoCD
	// Applications are being removed.
	ReasonDeletingApplications = "DeletingApplications"
	// ReasonDeletingAppProject is set on the Deleting condition while the cluster's ArgoCD
	// AppProject is being removed.
	ReasonDeletingAppProject = "DeletingAppProject"
	// ReasonDeletingClusterSecret is set on the Deleting condition while the cluster's ArgoCD
	// cluster Secret is held by finalizers of other controllers.
	ReasonDeletingClusterSecret = "DeletingClusterSecret"
	// ReasonApplyingDeletionPolicy is set on the Deleting condition while ArgoCD syncs the root
	// Application, so the child Applications carry the finalizers matching cleanupOnDeletion
	// before they are deleted.
	ReasonApplyingDeletionPolicy = "ApplyingDeletionPolicy"
	// ReasonDeletionBlockedByPause is set on the Deleting condition while the cluster is paused:
	// ArgoCD cannot apply cleanupOnDeletion until spec.lifecycle.pause is set to false.
	ReasonDeletionBlockedByPause = "DeletionBlockedByPause"
	// ReasonDeletionBlockedBySyncFailure is set on the Deleting condition when ArgoCD failed to
	// sync the root Application, which has to be fixed for the deletion to go on.
	ReasonDeletionBlockedBySyncFailure = "DeletionBlockedBySyncFailure"
	// ReasonDeletionFailed is set on the Deleting condition when a deletion step fails.
	ReasonDeletionFailed = "DeletionFailed"
)

// Values of ClusterStatus.Phase.
const (
	ClusterPhaseDeployed  = "Deployed"
	ClusterPhaseDeploying = "Deploying"
	ClusterPhaseOutOfSync = "OutOfSync"
	ClusterPhaseError     = "Error"
	ClusterPhasePaused    = "Paused"
	ClusterPhaseUnknown   = "Unknown"
	// ClusterPhaseDeleting is set while the cluster is removed from ArgoCD.
	ClusterPhaseDeleting = "Deleting"
	// ClusterPhaseDeletionBlocked is set while the deletion waits on an action of the user, given
	// in the Deleting condition.
	ClusterPhaseDeletionBlocked = "DeletionBlocked"
)

// DeploymentTopology defines whether the cluster is hyperconverged or decoupled.
// +kubebuilder:validation:Enum=Hyperconverged;Decoupled
type DeploymentTopology string

const (
	// DeploymentTopologyHyperconverged - Storage and workload run on the same cluster.
	DeploymentTopologyHyperconverged DeploymentTopology = "Hyperconverged"

	// DeploymentTopologyDecoupled - Storage and workload run on separate clusters.
	DeploymentTopologyDecoupled DeploymentTopology = "Decoupled"
)

// ClusterType defines the type of cluster.
// +kubebuilder:validation:Enum=Storage;Workload;Management
type ClusterType string

const (
	// ClusterTypeStorage - Dedicated storage cluster.
	ClusterTypeStorage ClusterType = "Storage"

	// ClusterTypeWorkload - Dedicated workload/hypervisor cluster.
	ClusterTypeWorkload ClusterType = "Workload"

	// ClusterTypeManagement - Dedicated management cluster.
	ClusterTypeManagement ClusterType = "Management"
)

// TalosManagementMode defines the management mode for the Talos cluster.
// +kubebuilder:validation:Enum=Unmanaged;Import;Full
type TalosManagementMode string

const (
	// TalosManagementUnmanaged - The Talos cluster is not managed by the operator. This requires an externally managed installation and configuration of Talos.
	TalosManagementUnmanaged TalosManagementMode = "Unmanaged"

	// TalosManagementImport - The operator imports an already installed Talos cluster and manages its configuration.
	TalosManagementImport TalosManagementMode = "Import"

	// TalosManagementFull - The Talos cluster is fully installed and configured by the operator.
	TalosManagementFull TalosManagementMode = "Full"
)

// ClusterSpec defines the desired state of Cluster.
// +kubebuilder:validation:XValidation:rule="!has(self.deploymentTopology) || size(self.deploymentTopology) == 0 ? has(self.type) && string(self.type) == 'Management' : true",message="Type must be Management when topology is empty"
// +kubebuilder:validation:XValidation:rule="has(self.deploymentTopology) && self.deploymentTopology == 'Decoupled' ? has(self.type) && (string(self.type) == 'Storage' || string(self.type) == 'Workload') : true",message="Type must be Storage or Workload when topology is Decoupled"
type ClusterSpec struct {
	// DeploymentTopology defines whether the cluster is hyperconverged or decoupled.
	// +optional
	// +kubebuilder:validation:Enum=Hyperconverged;Decoupled
	DeploymentTopology DeploymentTopology `json:"deploymentTopology,omitempty"`

	// Type specifies the cluster type (Storage, Workload, Management).
	// +optional
	Type *ClusterType `json:"type,omitempty"`

	// TalosManagementMode specifies how Talos configuration should be managed.
	// +optional
	// +kubebuilder:default=Unmanaged
	// +kubebuilder:validation:Enum=Unmanaged;Import;Full
	TalosManagementMode TalosManagementMode `json:"talosManagementMode,omitempty"`

	// TalosManagerConfiguration is a YAML dict of unknown values that will be passed to the talos-manager chart.
	// It must be an object (map); scalars and lists are rejected.
	// +optional
	// +kubebuilder:validation:Type=object
	// +kubebuilder:pruning:PreserveUnknownFields
	TalosManagerConfiguration *apiextensionsv1.JSON `json:"talosManagerConfiguration,omitempty"`

	// Region is the geographic region where this cluster is located.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Region string `json:"region"`

	// AvailabilityZone is the availability zone identifier within the region.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	AvailabilityZone string `json:"availabilityZone"`

	// SystemConfiguration is a YAML dict of unknown values that will be passed to the system configuration chart.
	// It must be an object (map); scalars and lists are rejected.
	// +optional
	// +kubebuilder:validation:Type=object
	// +kubebuilder:pruning:PreserveUnknownFields
	SystemConfiguration *apiextensionsv1.JSON `json:"systemConfiguration,omitempty"`

	// SystemLocation specifies the location of the Superphenix system chart.
	// +optional
	SystemLocation *SystemLocationSpec `json:"systemLocation,omitempty"`

	// Version is the Superphenix version for this cluster.
	// It must follow semantic versioning.
	// If not specified, the default value from the controller configuration is used.
	// +optional
	// +kubebuilder:validation:Pattern=`^v?([0-9]+)(\.[0-9]+)?(\.[0-9]+)?(-([0-9A-Za-z\-.]+))?(\+([0-9A-Za-z\-.]+))?$`
	Version string `json:"version,omitempty"`

	// Connection defines the parameters to connect to the remote cluster.
	// +kubebuilder:validation:Required
	Connection *ClusterConnectionSpec `json:"connection"`

	// Lifecycle defines the lifecycle settings for the cluster.
	// +optional
	Lifecycle *ClusterLifecycleSpec `json:"lifecycle,omitempty"`
}

// SystemLocationSpec defines the location of the Superphenix system chart.
type SystemLocationSpec struct {
	// RepoURL is the URL of the repository where the Superphenix system chart is located.
	// If not specified, the default value from the controller configuration is used.
	// +optional
	RepoURL string `json:"repoURL,omitempty"`

	// ChartName is the name of the Superphenix system chart.
	// If not specified, the default value from the controller configuration is used.
	// +optional
	ChartName string `json:"chartName,omitempty"`
}

// ClusterLifecycleSpec defines the lifecycle settings for the cluster.
type ClusterLifecycleSpec struct {
	// Pause allows to temporarily pause the synchronization of the Superphenix stack on this cluster.
	// When set to true, an ArgoCD sync window is added to the cluster's project to prevent any automated or manual sync.
	// The deletion of a paused cluster waits until it is unpaused, so ArgoCD can first apply cleanupOnDeletion.
	// +optional
	// +kubebuilder:default=false
	Pause bool `json:"pause,omitempty"`

	// Manual allows to disable the autosync of all applications on this cluster.
	// When set to true, "forceManual" is passed to the Superphenix system chart. The root Application,
	// which only deploys the child Applications, keeps syncing automatically but only prunes the child
	// Applications removed from the chart on a manual sync.
	// +optional
	// +kubebuilder:default=false
	Manual bool `json:"manual,omitempty"`

	// CleanupOnDeletion makes the deletion of the cluster also delete what Superphenix deployed on it.
	// Deleting a Cluster always removes its ArgoCD Applications, AppProject and cluster Secret.
	// When false, what is running on the cluster is left in place, except for the applications that
	// opted in individually with "apps.<name>.automation.cleanupOnDeletion" in systemConfiguration.
	// When true, the ArgoCD resources finalizer is set on all the cluster's child Applications
	// (through the system chart's "cleanupOnDeletion" value) and on its talos-manager Application, so
	// their deletion is cascaded to the cluster. Child Applications no longer rendered by the chart
	// follow this field only. This option is dangerous and should usually be set to true only before
	// a deletion is planned to avoid any accident.
	// +optional
	// +kubebuilder:default=false
	CleanupOnDeletion bool `json:"cleanupOnDeletion,omitempty"`
}

// ConnectionMode defines how the operator connects to the cluster.
// +kubebuilder:validation:Enum=Remote;Local
type ConnectionMode string

const (
	// ConnectionModeRemote - Connect to a remote cluster via URL and Secret.
	ConnectionModeRemote ConnectionMode = "Remote"

	// ConnectionModeLocal - Connect to the local cluster (the one where the operator is running).
	ConnectionModeLocal ConnectionMode = "Local"
)

// ClusterConnectionSpec defines the parameters to connect to the remote cluster.
// +kubebuilder:validation:XValidation:rule="!has(self.mode) || self.mode != 'Remote' || has(self.secretRef)",message="secretRef is required when mode is Remote"
type ClusterConnectionSpec struct {
	// Mode specifies the connection mode (Remote or Local).
	// +kubebuilder:validation:Required
	// +kubebuilder:default=Local
	Mode ConnectionMode `json:"mode"`

	// URL is the address of the remote cluster API server.
	// This is required when Mode is Remote and ignored when Mode is Local.
	// +optional
	URL string `json:"url,omitempty"`

	// SecretRef is a reference to a secret containing the connection credentials.
	// This is required when Mode is Remote and ignored when Mode is Local.
	// +optional
	SecretRef *SecretReference `json:"secretRef,omitempty"`
}

// SecretReference defines a reference to a Secret.
type SecretReference struct {
	// Name of the secret
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Namespace of the secret. If empty, the namespace of the Cluster is used.
	// +optional
	Namespace string `json:"namespace,omitempty"`
}

// ClusterStatus defines the observed state of Cluster.
type ClusterStatus struct {
	// Phase represents the current phase of the cluster lifecycle.
	// +kubebuilder:validation:Enum=Deployed;Deploying;OutOfSync;Error;Paused;Unknown;Deleting;DeletionBlocked
	// +optional
	Phase string `json:"phase,omitempty"`

	// SuperphenixVersion is the actual Superphenix version currently running on the cluster.
	// +optional
	SuperphenixVersion string `json:"superphenixVersion,omitempty"`

	// KubernetesVersion is the version of the Kubernetes cluster.
	// +optional
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`

	// NodeCount is the number of nodes in the cluster.
	// +optional
	NodeCount int `json:"nodeCount,omitempty"`

	// Apps reports the state of each application deployed by the cluster's root
	// app-of-apps, keyed by application name.
	// +optional
	Apps map[string]ClusterApp `json:"apps,omitempty"`

	// CephClusters reports the state of each Ceph cluster running on the SPX cluster,
	// keyed by their FSID.
	// +optional
	CephClusters map[string]apiextensionsv1.JSON `json:"cephClusters,omitzero"`

	// Conditions represent the current state of the Cluster resource.
	// Standard condition types include:
	// - "Ready": the cluster is fully operational
	// - "Progressing": the cluster is being provisioned or updated
	// - "Degraded": the cluster has encountered issues
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// ObservedGeneration reflects the generation of the most recently observed Cluster.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// LastSync is the last time a sync was performed on the cluster.
	// +optional
	LastSync *metav1.Time `json:"lastSync,omitempty"`

	// PXESetupDone lists hostname of machines that have been set up for PXE
	// when using TalosManagementModeFull.
	// +optional
	PXESetupDone []string `json:"pxeSetupDone,omitempty"`
}

// ClusterApp reports the observed state of a single application belonging to the
// cluster's app-of-apps tree.
type ClusterApp struct {
	// Name is the application name.
	Name string `json:"name"`

	// Status is the health status of the Application (e.g. Healthy, Degraded, Progressing).
	// +optional
	Status string `json:"status,omitempty"`

	// LastRefresh is the last time ArgoCD reconciled the Application against its source.
	// +optional
	LastRefresh *metav1.Time `json:"lastRefresh,omitempty"`

	// LastSync is the last time a sync operation on the Application completed.
	// +optional
	LastSync *metav1.Time `json:"lastSync,omitempty"`

	// Version is the target revision of the Application source.
	// +optional
	Version string `json:"version,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="Topology",type=string,JSONPath=`.spec.deploymentTopology`
// +kubebuilder:printcolumn:name="Type",type=string,JSONPath=`.spec.type`
// +kubebuilder:printcolumn:name="Region",type=string,JSONPath=`.spec.region`
// +kubebuilder:printcolumn:name="AZ",type=string,JSONPath=`.spec.availabilityZone`
// +kubebuilder:printcolumn:name="SPX version",type=string,JSONPath=`.status.superphenixVersion`
// +kubebuilder:printcolumn:name="K8S version",type=string,JSONPath=`.status.kubernetesVersion`
// +kubebuilder:printcolumn:name="Nodes",type=integer,JSONPath=`.status.nodeCount`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// Cluster represents a Superphenix cluster deployment.
// A cluster is an availability zone (AZ) where the full Superphenix stack is deployed.
type Cluster struct {
	metav1.TypeMeta `json:",inline"`

	// Metadata is a standard object metadata.
	// +required
	metav1.ObjectMeta `json:"metadata"`

	// Spec defines the desired state of Cluster.
	// +required
	Spec ClusterSpec `json:"spec"`

	// Status defines the observed state of Cluster.
	// +optional
	Status ClusterStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ClusterList contains a list of Cluster
type ClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Cluster `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Cluster{}, &ClusterList{})
}
