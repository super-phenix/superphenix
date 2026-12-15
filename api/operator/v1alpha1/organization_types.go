package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// OrganizationSpec defines the desired state of Organization.
// Organizations are bound to organizations of Superphenix, created through the Superphenix API or
// console: the operator never creates them.
type OrganizationSpec struct {
	// OrganizationID is the Superphenix organization UUID.
	// It must be a valid UUIDv4 and is immutable once set.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="organizationID is immutable"
	// +kubebuilder:validation:Pattern=`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`
	OrganizationID string `json:"organizationID"`

	// Name allows overriding the name of the organization in the GitOps resources.
	// It must be a valid Kubernetes label value (RFC 1123/6399).
	// +optional
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$`
	Name string `json:"name,omitempty"`
}

// OrganizationStatus defines the observed state of Organization.
type OrganizationStatus struct {
	// Conditions represent the current state of the Organization resource.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// ObservedGeneration reflects the generation of the most recently observed Organization.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// DisplayName is the effective name of the organization (either the override or the metadata name).
	// +optional
	DisplayName string `json:"displayName,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="OrganizationID",type=string,JSONPath=`.spec.organizationID`
// +kubebuilder:printcolumn:name="Display Name",type=string,JSONPath=`.status.displayName`
// +kubebuilder:printcolumn:name="Bound",type=string,JSONPath=`.status.conditions[?(@.type=="Bound")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// The spec cannot be removed once set: that would bypass the organizationID immutability rule.
// Organizations created without a spec stay updatable (e.g. to remove their finalizer).
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.spec) || has(self.spec)",message="spec cannot be removed"
// The name is used in the GitOps resources: it must be an RFC 1123 label.
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 63 && self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="metadata.name must be an RFC 1123 label: at most 63 lowercase alphanumeric characters or '-', starting and ending with an alphanumeric character"

// Organization represents a Superphenix organization onboarded via GitOps.
type Organization struct {
	metav1.TypeMeta `json:",inline"`

	// Metadata is a standard object metadata.
	// +required
	metav1.ObjectMeta `json:"metadata"`

	// Spec defines the desired state of Organization.
	// +optional
	Spec OrganizationSpec `json:"spec,omitzero"`

	// Status defines the observed state of Organization.
	// +optional
	Status OrganizationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// OrganizationList contains a list of Organization.
type OrganizationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Organization `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Organization{}, &OrganizationList{})
}
