package cluster

import (
	"context"
	"errors"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestDeleteLegacyClustersConfigMapRetries(t *testing.T) {
	oldBackoff := legacyCleanupBackoff
	legacyCleanupBackoff = wait.Backoff{Duration: time.Millisecond, Factor: 1, Steps: 3}
	t.Cleanup(func() { legacyCleanupBackoff = oldBackoff })

	newClient := func(failures int) client.Client {
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: LegacyClustersConfigMapName, Namespace: testNamespace}}
		return fake.NewClientBuilder().WithObjects(cm).WithInterceptorFuncs(interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				if failures > 0 {
					failures--
					return errors.New("transient")
				}
				return c.Delete(ctx, obj, opts...)
			},
		}).Build()
	}
	key := types.NamespacedName{Name: LegacyClustersConfigMapName, Namespace: testNamespace}

	t.Run("deletes it after transient errors", func(t *testing.T) {
		c := newClient(2)
		if err := deleteLegacyClustersConfigMap(context.Background(), c, testNamespace, LegacyClustersConfigMapName); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := c.Get(context.Background(), key, &corev1.ConfigMap{}); !apierrors.IsNotFound(err) {
			t.Fatalf("ConfigMap still present (err=%v)", err)
		}
	})

	t.Run("reports the last error once out of attempts", func(t *testing.T) {
		c := newClient(10)
		err := deleteLegacyClustersConfigMap(context.Background(), c, testNamespace, LegacyClustersConfigMapName)
		if err == nil || err.Error() != "transient" {
			t.Fatalf("expected the transient error, got %v", err)
		}
	})

	t.Run("does nothing without a namespace", func(t *testing.T) {
		c := newClient(10)
		if err := deleteLegacyClustersConfigMap(context.Background(), c, "", LegacyClustersConfigMapName); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
