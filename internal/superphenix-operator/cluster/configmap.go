package cluster

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
)

// legacyClustersConfigMapName is the ConfigMap in which earlier versions of the operator registered
// every cluster, as one empty entry per cluster name. Nothing read it and it is no longer written.
// Installations that renamed it (--clusters-configmap-name) are not cleaned up.
//
// Deprecated: this legacy cleanup (this file and its call in cleanupCluster) can be removed in a
// future version, once no supported upgrade path starts from a version that created the ConfigMap.
const legacyClustersConfigMapName = "superphenix-clusters-config"

// removeClusterFromLegacyConfigMap removes the cluster's entry from the legacy clusters ConfigMap,
// and deletes the ConfigMap once no entry is left.
//
// Deprecated: see legacyClustersConfigMapName.
func (r *Reconciler) removeClusterFromLegacyConfigMap(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	cm := &corev1.ConfigMap{}
	err := r.Get(ctx, types.NamespacedName{Name: legacyClustersConfigMapName, Namespace: r.OperatorNamespace}, cm)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	if _, ok := cm.Data[cluster.Name]; ok {
		delete(cm.Data, cluster.Name)
		if len(cm.Data) > 0 || len(cm.BinaryData) > 0 {
			return r.Update(ctx, cm)
		}
	}

	if len(cm.Data) == 0 && len(cm.BinaryData) == 0 {
		rv := cm.ResourceVersion
		return client.IgnoreNotFound(r.Delete(ctx, cm, client.Preconditions{ResourceVersion: &rv}))
	}
	return nil
}
