package cluster

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

// LegacyClustersConfigMapName is the default name of the ConfigMap in which earlier versions of the
// operator registered every cluster, as one empty entry per cluster name. Nothing read it and it is
// no longer written: LegacyClustersConfigMapCleanup deletes it.
//
// This legacy cleanup (this file and the deprecated --clusters-configmap-name flag) can be removed
// in a future version, once no supported upgrade path starts from a version that created the
// ConfigMap.
const LegacyClustersConfigMapName = "superphenix-clusters-config"

// legacyCleanupBackoff spaces the attempts to delete the legacy ConfigMap (about a minute in total).
var legacyCleanupBackoff = wait.Backoff{Duration: time.Second, Factor: 2, Steps: 7, Cap: 30 * time.Second}

// LegacyClustersConfigMapCleanup returns a manager Runnable deleting the legacy clusters ConfigMap
// each time the operator starts. It runs on the leader only. A failure is logged, without stopping
// the operator: the next start tries again. See LegacyClustersConfigMapName.
func LegacyClustersConfigMapCleanup(c client.Client, namespace, name string) manager.Runnable {
	return manager.RunnableFunc(func(ctx context.Context) error {
		if err := deleteLegacyClustersConfigMap(ctx, c, namespace, name); err != nil {
			logf.FromContext(ctx).Error(err, "Failed to delete the legacy clusters ConfigMap", "namespace", namespace, "name", name)
		}
		return nil
	})
}

// deleteLegacyClustersConfigMap deletes the legacy clusters ConfigMap, retrying on errors. A missing
// ConfigMap is not an error.
func deleteLegacyClustersConfigMap(ctx context.Context, c client.Client, namespace, name string) error {
	if namespace == "" || name == "" {
		return nil
	}
	log := logf.FromContext(ctx)
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	var lastErr error
	err := wait.ExponentialBackoffWithContext(ctx, legacyCleanupBackoff, func(ctx context.Context) (bool, error) {
		err := c.Delete(ctx, cm)
		switch {
		case err == nil:
			log.Info("Deleted the legacy clusters ConfigMap", "namespace", namespace, "name", name)
			return true, nil
		case client.IgnoreNotFound(err) == nil:
			return true, nil
		default:
			lastErr = err
			return false, nil
		}
	})
	if err != nil && lastErr != nil {
		return lastErr
	}
	return err
}
