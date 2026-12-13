package argocd

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// Group and Version of the ArgoCD API.
const (
	Group   = "argoproj.io"
	Version = "v1alpha1"
)

// ResourcesFinalizer makes ArgoCD delete the resources an Application or AppProject manages
// before the object itself is removed.
const ResourcesFinalizer = "resources-finalizer.argocd.argoproj.io"

var (
	// ApplicationGVK is the GroupVersionKind of an ArgoCD Application.
	ApplicationGVK = schema.GroupVersionKind{Group: Group, Version: Version, Kind: "Application"}
	// ApplicationListGVK is the GroupVersionKind of a list of ArgoCD Applications.
	ApplicationListGVK = schema.GroupVersionKind{Group: Group, Version: Version, Kind: "ApplicationList"}
	// AppProjectGVK is the GroupVersionKind of an ArgoCD AppProject.
	AppProjectGVK = schema.GroupVersionKind{Group: Group, Version: Version, Kind: "AppProject"}
)

// SetResourcesFinalizer adds or removes ResourcesFinalizer on obj depending on enabled.
func SetResourcesFinalizer(obj client.Object, enabled bool) {
	if enabled {
		controllerutil.AddFinalizer(obj, ResourcesFinalizer)
	} else {
		controllerutil.RemoveFinalizer(obj, ResourcesFinalizer)
	}
}
