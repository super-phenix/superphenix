package argocd

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Group and Version of the ArgoCD API.
const (
	Group   = "argoproj.io"
	Version = "v1alpha1"
)

// ResourcesFinalizer makes ArgoCD delete the resources an Application or AppProject manages
// before the object itself is removed.
const ResourcesFinalizer = "resources-finalizer.argocd.argoproj.io"

// finalizerDomain is shared by every ArgoCD finalizer: the resources finalizer and its
// "/foreground" and "/background" variants, and the post-delete hook finalizers.
const finalizerDomain = "argocd.argoproj.io"

var (
	// ApplicationGVK is the GroupVersionKind of an ArgoCD Application.
	ApplicationGVK = schema.GroupVersionKind{Group: Group, Version: Version, Kind: "Application"}
	// ApplicationListGVK is the GroupVersionKind of a list of ArgoCD Applications.
	ApplicationListGVK = schema.GroupVersionKind{Group: Group, Version: Version, Kind: "ApplicationList"}
	// AppProjectGVK is the GroupVersionKind of an ArgoCD AppProject.
	AppProjectGVK = schema.GroupVersionKind{Group: Group, Version: Version, Kind: "AppProject"}
)

// WithoutFinalizers returns finalizers without the ArgoCD ones. An Application without them is
// deleted by ArgoCD without deleting (or running post-delete hooks on) what it deployed.
// The input slice is not modified.
func WithoutFinalizers(finalizers []string) []string {
	return slices.DeleteFunc(slices.Clone(finalizers), func(f string) bool {
		return strings.Contains(f, finalizerDomain)
	})
}
