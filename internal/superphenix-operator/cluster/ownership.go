package cluster

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
)

// The root and talos-manager Applications of a Cluster are tracked by the ClusterLabel, not by an
// owner reference: the garbage collector would otherwise delete them as soon as the Cluster is
// deleted with the foreground (or orphan) propagation policy, bypassing the staged cleanup of
// reconcileDeletion (pause gate, finalizers matching cleanupOnDeletion). The operator only manages
// Clusters of its own namespace, so their names are unique.

// clusterGroupKind identifies owner references to a Cluster.
var clusterGroupKind = schema.GroupKind{Group: operatorv1alpha1.GroupVersion.Group, Kind: "Cluster"}

// belongsToCluster reports whether obj is an Application of the cluster: it carries the cluster's
// ClusterLabel or, without the label (created by an earlier version), the cluster controls it.
func belongsToCluster(obj metav1.Object, cluster *operatorv1alpha1.Cluster) bool {
	if name, ok := obj.GetLabels()[version.ClusterLabel]; ok {
		return name == cluster.Name
	}
	return metav1.IsControlledBy(obj, cluster)
}

// isClusterOwnerRef reports whether ref points to a Cluster named name, whatever its UID: a Cluster
// deleted and re-created with the same name takes its Applications over.
func isClusterOwnerRef(ref metav1.OwnerReference, name string) bool {
	gv, err := schema.ParseGroupVersion(ref.APIVersion)
	return err == nil && gv.Group == clusterGroupKind.Group && ref.Kind == clusterGroupKind.Kind && ref.Name == name
}

// claimApplication makes app an Application of the cluster: it refuses an Application of another
// cluster or controlled by another object, and removes the owner references to the cluster that
// earlier versions set. The caller sets the ClusterLabel.
func claimApplication(app client.Object, cluster *operatorv1alpha1.Cluster) error {
	if name, ok := app.GetLabels()[version.ClusterLabel]; ok && name != cluster.Name {
		return fmt.Errorf("%w: Application %s belongs to cluster %s", errConfig, app.GetName(), name)
	}
	if ref := metav1.GetControllerOf(app); ref != nil && !isClusterOwnerRef(*ref, cluster.Name) {
		return fmt.Errorf("%w: Application %s is controlled by %s %s", errConfig, app.GetName(), ref.Kind, ref.Name)
	}
	refs := app.GetOwnerReferences()
	kept := refs[:0:0]
	for _, ref := range refs {
		if !isClusterOwnerRef(ref, cluster.Name) {
			kept = append(kept, ref)
		}
	}
	if len(kept) != len(refs) {
		app.SetOwnerReferences(kept)
	}
	return nil
}

// clusterForApplication maps an event on a root or talos-manager Application to its Cluster, read
// from the ClusterLabel. Events on child Applications are ignored, as they were with the
// owner-based watch: the Cluster status is computed from its root Application.
func (r *Reconciler) clusterForApplication(_ context.Context, app *metav1.PartialObjectMetadata) []reconcile.Request {
	labels := app.GetLabels()
	name := labels[version.ClusterLabel]
	if name == "" || (r.OperatorNamespace != "" && app.GetNamespace() != r.OperatorNamespace) {
		return nil
	}
	cluster := &operatorv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if labels[version.RootApplicationLabel] != "true" && app.GetName() != talosManagerAppName(cluster) {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: name, Namespace: app.GetNamespace()}}}
}
