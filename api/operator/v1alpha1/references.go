package v1alpha1

import "k8s.io/apimachinery/pkg/types"

// Key returns the Secret's name and namespace, defaulting the namespace to defaultNamespace
// (the namespace of the referencing object) when it is empty.
func (r SecretReference) Key(defaultNamespace string) types.NamespacedName {
	return referenceKey(r.Name, r.Namespace, defaultNamespace)
}

// Key returns the Organization's name and namespace, defaulting the namespace to
// defaultNamespace (the namespace of the referencing object) when it is empty.
func (r OrganizationReference) Key(defaultNamespace string) types.NamespacedName {
	return referenceKey(r.Name, r.Namespace, defaultNamespace)
}

// Key returns the Cluster's name and namespace, defaulting the namespace to defaultNamespace
// (the namespace of the referencing object) when it is empty.
func (r AvailabilityZoneReference) Key(defaultNamespace string) types.NamespacedName {
	return referenceKey(r.Name, r.Namespace, defaultNamespace)
}

func referenceKey(name, namespace, defaultNamespace string) types.NamespacedName {
	if namespace == "" {
		namespace = defaultNamespace
	}
	return types.NamespacedName{Name: name, Namespace: namespace}
}
