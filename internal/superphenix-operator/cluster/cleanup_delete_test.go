package cluster

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestDeleteArgoObjectConfirmsAbsence(t *testing.T) {
	newApp := func() *unstructured.Unstructured {
		app := &unstructured.Unstructured{}
		app.SetGroupVersionKind(applicationGVK)
		app.SetName("c1-rook")
		app.SetNamespace(testNamespace)
		return app
	}

	t.Run("an Application without finalizers is gone", func(t *testing.T) {
		r := newPhaseTestReconciler(t, interceptor.Funcs{}, newApp())
		gone, err := r.deleteArgoObject(context.Background(), newApp())
		if err != nil || !gone {
			t.Fatalf("deleteArgoObject() = %t, %v, want gone", gone, err)
		}
	})

	t.Run("a finalizer added after the read keeps it pending", func(t *testing.T) {
		r := newPhaseTestReconciler(t, interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				// Another controller adds its finalizer between the operator's read and its DELETE.
				live := newApp()
				if err := c.Get(ctx, client.ObjectKeyFromObject(obj), live); err != nil {
					return err
				}
				live.SetFinalizers([]string{"example.com/other"})
				if err := c.Update(ctx, live); err != nil {
					return err
				}
				return c.Delete(ctx, obj, opts...)
			},
		}, newApp())
		gone, err := r.deleteArgoObject(context.Background(), newApp())
		if err != nil || gone {
			t.Fatalf("deleteArgoObject() = %t, %v, want pending", gone, err)
		}
	})
}
