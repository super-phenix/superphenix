package cluster

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
	"github.com/super-phenix/superphenix/pkg/argocd"
)

func clusterRef(name string, uid types.UID, controller bool) metav1.OwnerReference {
	return metav1.OwnerReference{
		APIVersion: operatorv1alpha1.GroupVersion.String(), Kind: "Cluster", Name: name, UID: uid, Controller: ptr.To(controller),
	}
}

func TestBelongsToCluster(t *testing.T) {
	cluster := &operatorv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1", UID: "c1-uid"}}
	app := func(labels map[string]string, refs ...metav1.OwnerReference) *unstructured.Unstructured {
		a := &unstructured.Unstructured{}
		a.SetLabels(labels)
		a.SetOwnerReferences(refs)
		return a
	}
	for name, tc := range map[string]struct {
		app  *unstructured.Unstructured
		want bool
	}{
		"labelled for the cluster":             {app(map[string]string{version.ClusterLabel: "c1"}), true},
		"labelled for another cluster":         {app(map[string]string{version.ClusterLabel: "c2"}, clusterRef("c1", "c1-uid", true)), false},
		"legacy, controlled by the cluster":    {app(nil, clusterRef("c1", "c1-uid", true)), true},
		"legacy, controlled by another object": {app(nil, clusterRef("c1", "old-uid", true)), false},
		"no label nor owner":                   {app(nil), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := belongsToCluster(tc.app, cluster); got != tc.want {
				t.Fatalf("belongsToCluster() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestClaimApplication(t *testing.T) {
	cluster := &operatorv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1", UID: "c1-uid"}}

	t.Run("removes the owner references to the cluster, keeping the others", func(t *testing.T) {
		other := metav1.OwnerReference{APIVersion: "v1", Kind: "ConfigMap", Name: "cm", UID: "cm-uid"}
		app := &unstructured.Unstructured{}
		app.SetOwnerReferences([]metav1.OwnerReference{clusterRef("c1", "c1-uid", true), clusterRef("c1", "old-uid", false), other})
		if err := claimApplication(app, cluster); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if refs := app.GetOwnerReferences(); len(refs) != 1 || refs[0] != other {
			t.Fatalf("unexpected owner references: %#v", refs)
		}
	})

	t.Run("refuses an Application of another cluster", func(t *testing.T) {
		app := &unstructured.Unstructured{}
		app.SetLabels(map[string]string{version.ClusterLabel: "c2"})
		if err := claimApplication(app, cluster); !errors.Is(err, errConfig) {
			t.Fatalf("expected a configuration error, got %v", err)
		}
	})

	t.Run("refuses an Application controlled by another object", func(t *testing.T) {
		app := &unstructured.Unstructured{}
		app.SetOwnerReferences([]metav1.OwnerReference{clusterRef("c2", "c2-uid", true)})
		if err := claimApplication(app, cluster); !errors.Is(err, errConfig) {
			t.Fatalf("expected a configuration error, got %v", err)
		}
	})
}

func TestClusterForApplication(t *testing.T) {
	r := &Reconciler{OperatorNamespace: "ops"}
	app := func(namespace, name string, labels map[string]string) *metav1.PartialObjectMetadata {
		return &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: labels}}
	}
	c1 := []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: "ops", Name: "c1"}}}
	for name, tc := range map[string]struct {
		app  *metav1.PartialObjectMetadata
		want []reconcile.Request
	}{
		"root":            {app("ops", "c1", map[string]string{version.ClusterLabel: "c1", version.RootApplicationLabel: "true"}), c1},
		"talos-manager":   {app("ops", TalosManagerApp+"-c1", map[string]string{version.ClusterLabel: "c1"}), c1},
		"child":           {app("ops", "c1-rook", map[string]string{version.ClusterLabel: "c1"}), nil},
		"no label":        {app("ops", "c1", map[string]string{version.RootApplicationLabel: "true"}), nil},
		"other namespace": {app("other", "c1", map[string]string{version.ClusterLabel: "c1", version.RootApplicationLabel: "true"}), nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := r.clusterForApplication(context.Background(), tc.app)
			if len(got) != len(tc.want) || (len(got) == 1 && got[0] != tc.want[0]) {
				t.Fatalf("clusterForApplication() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSetPrunedChildFinalizerChecksOwnership(t *testing.T) {
	cluster := &operatorv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "c1", Namespace: testNamespace},
		Spec:       operatorv1alpha1.ClusterSpec{Lifecycle: &operatorv1alpha1.ClusterLifecycleSpec{CleanupOnDeletion: false}},
	}
	app := func(name, clusterLabel string) *unstructured.Unstructured {
		a := &unstructured.Unstructured{}
		a.SetGroupVersionKind(applicationGVK)
		a.SetName(name)
		a.SetNamespace(testNamespace)
		a.SetLabels(map[string]string{version.ClusterLabel: clusterLabel})
		a.SetFinalizers([]string{argocd.ResourcesFinalizer})
		return a
	}
	// c1-rook is a child of c1. c1-velero is the root Application of a Cluster named "c1-velero",
	// created after c1's velero child was removed from the chart, under the same name.
	r := newPhaseTestReconciler(t, interceptor.Funcs{}, app("c1-rook", "c1"), app("c1-velero", "c1-velero"))

	for _, name := range []string{"c1-rook", "c1-velero"} {
		resource := map[string]any{"group": "argoproj.io", "kind": "Application", "name": name, "requiresPruning": true}
		if err := r.setPrunedChildFinalizer(context.Background(), cluster, resource); err != nil {
			t.Fatalf("%s: unexpected error: %v", name, err)
		}
	}

	finalizers := func(name string) []string {
		a := app(name, "")
		if err := r.Get(context.Background(), types.NamespacedName{Name: name, Namespace: testNamespace}, a); err != nil {
			t.Fatal(err)
		}
		return a.GetFinalizers()
	}
	if f := finalizers("c1-rook"); len(f) != 0 {
		t.Errorf("c1-rook: finalizers = %v, want none (cleanupOnDeletion=false)", f)
	}
	if f := finalizers("c1-velero"); len(f) != 1 || f[0] != argocd.ResourcesFinalizer {
		t.Errorf("c1-velero: finalizers = %v, want the root of the other Cluster left untouched", f)
	}
}
