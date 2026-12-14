package cluster

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/metrics"
	"github.com/super-phenix/superphenix/pkg/argocd"
)

var appProjectGVK = schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "AppProject"}

func newPhaseTestReconciler(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) *Reconciler {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := operatorv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(applicationGVK, meta.RESTScopeNamespace)
	mapper.Add(appProjectGVK, meta.RESTScopeNamespace)
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithRESTMapper(mapper).
		WithObjects(objs...).
		WithInterceptorFuncs(funcs).
		Build()
	return &Reconciler{Client: c, Scheme: scheme, OperatorNamespace: testNamespace}
}

func talosManagerApp(cluster string) *unstructured.Unstructured {
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(applicationGVK)
	app.SetName(TalosManagerApp + "-" + cluster)
	app.SetNamespace(testNamespace)
	return app
}

func TestRunTalosPhaseUnmanagedRemovesTalosManager(t *testing.T) {
	cluster := &operatorv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "c1", Namespace: testNamespace, UID: "c1-uid"},
		Spec:       operatorv1alpha1.ClusterSpec{TalosManagementMode: operatorv1alpha1.TalosManagementUnmanaged},
	}
	owned := func(uid types.UID) *unstructured.Unstructured {
		app := talosManagerApp("c1")
		app.SetOwnerReferences([]metav1.OwnerReference{{
			APIVersion: operatorv1alpha1.GroupVersion.String(), Kind: "Cluster", Name: "c1", UID: uid, Controller: ptr.To(true),
		}})
		return app
	}

	t.Run("keeps an Application controlled by another owner", func(t *testing.T) {
		r := newPhaseTestReconciler(t, interceptor.Funcs{}, owned("other-uid"))
		if res := r.runTalosPhase(context.Background(), cluster); res.Err != nil {
			t.Fatalf("unexpected error: %v", res.Err)
		}
		if err := r.Get(context.Background(), types.NamespacedName{Name: TalosManagerApp + "-c1", Namespace: testNamespace}, talosManagerApp("c1")); err != nil {
			t.Fatalf("foreign talos-manager Application was deleted (err=%v)", err)
		}
	})

	t.Run("deletes an existing Application without its ArgoCD finalizer", func(t *testing.T) {
		app := owned(cluster.UID)
		// With the finalizer kept, the fake client would only mark it as being deleted.
		app.SetFinalizers([]string{argocd.ResourcesFinalizer})
		r := newPhaseTestReconciler(t, interceptor.Funcs{}, app)
		if res := r.runTalosPhase(context.Background(), cluster); res.Err != nil {
			t.Fatalf("unexpected error: %v", res.Err)
		}
		err := r.Get(context.Background(), types.NamespacedName{Name: TalosManagerApp + "-c1", Namespace: testNamespace}, talosManagerApp("c1"))
		if !apierrors.IsNotFound(err) {
			t.Fatalf("talos-manager Application still present (err=%v)", err)
		}
	})

	t.Run("no Application is a no-op", func(t *testing.T) {
		r := newPhaseTestReconciler(t, interceptor.Funcs{})
		if res := r.runTalosPhase(context.Background(), cluster); res.Err != nil {
			t.Fatalf("unexpected error: %v", res.Err)
		}
	})

	t.Run("read error is reported and nothing is deleted", func(t *testing.T) {
		boom := errors.New("boom")
		deleted := false
		r := newPhaseTestReconciler(t, interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				return boom
			},
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				deleted = true
				return c.Delete(ctx, obj, opts...)
			},
		}, owned(cluster.UID))
		if res := r.runTalosPhase(context.Background(), cluster); !errors.Is(res.Err, boom) {
			t.Fatalf("err = %v, want %v", res.Err, boom)
		}
		if deleted {
			t.Fatal("Application deleted although it could not be read")
		}
	})
}

func TestRunTalosPhaseMissingConfiguration(t *testing.T) {
	cluster := &operatorv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "c1", Namespace: testNamespace},
		Spec: operatorv1alpha1.ClusterSpec{
			TalosManagementMode: operatorv1alpha1.TalosManagementImport,
			Connection:          &operatorv1alpha1.ClusterConnectionSpec{Mode: operatorv1alpha1.ConnectionModeLocal},
		},
	}
	r := newPhaseTestReconciler(t, interceptor.Funcs{})
	if res := r.runTalosPhase(context.Background(), cluster); res.Err == nil {
		t.Fatal("expected an error when talosManagerConfiguration is missing")
	}
}

func TestRunConnectionPhaseSkipsHealthWhenCredentialsFail(t *testing.T) {
	// Remote mode with a missing Secret: the ArgoCD cluster Secret cannot be built, so the phase
	// must fail without trying to reach the (bogus) API server.
	cluster := &operatorv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "c1", Namespace: testNamespace},
		Spec: operatorv1alpha1.ClusterSpec{
			Connection: &operatorv1alpha1.ClusterConnectionSpec{
				Mode:      operatorv1alpha1.ConnectionModeRemote,
				URL:       "https://203.0.113.1:6443",
				SecretRef: &operatorv1alpha1.SecretReference{Name: "missing"},
			},
		},
	}
	r := newPhaseTestReconciler(t, interceptor.Funcs{})
	res := r.runConnectionPhase(context.Background(), cluster)
	if res.Err == nil {
		t.Fatal("expected an error")
	}
	if res.Health.KubernetesVersion != "" || res.Health.NodeCount != 0 || res.Health.CephClusters != nil {
		t.Fatalf("health = %+v, want zero value", res.Health)
	}
	if meta.FindStatusCondition(cluster.Status.Conditions, operatorv1alpha1.ConditionTypeReachable) != nil {
		t.Fatal("Reachable condition set: health check should have been skipped")
	}
}

func TestRunArgoPhaseStopsAfterAppProjectOnConnectionError(t *testing.T) {
	cluster := &operatorv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "c1", Namespace: testNamespace, UID: "uid-c1"},
		Spec: operatorv1alpha1.ClusterSpec{
			Connection: &operatorv1alpha1.ClusterConnectionSpec{Mode: operatorv1alpha1.ConnectionModeLocal},
		},
	}
	connErr := errors.New("unreachable")
	r := newPhaseTestReconciler(t, interceptor.Funcs{}, cluster, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}})

	res := r.runArgoPhase(context.Background(), cluster, connErr)
	if !errors.Is(res.Err, connErr) {
		t.Fatalf("err = %v, want the connection error", res.Err)
	}
	if res.App != nil {
		t.Fatal("root Application must not be reconciled when the connection failed")
	}

	project := &unstructured.Unstructured{}
	project.SetGroupVersionKind(appProjectGVK)
	if err := r.Get(context.Background(), types.NamespacedName{Name: "c1", Namespace: testNamespace}, project); err != nil {
		t.Fatalf("AppProject should still be reconciled: %v", err)
	}
	app := &unstructured.Unstructured{}
	app.SetGroupVersionKind(applicationGVK)
	if err := r.Get(context.Background(), types.NamespacedName{Name: "c1", Namespace: testNamespace}, app); !apierrors.IsNotFound(err) {
		t.Fatalf("root Application should not exist (err=%v)", err)
	}
}

func TestRecordClusterMetrics(t *testing.T) {
	cluster := &operatorv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "metrics-c1", Namespace: testNamespace}}
	meta.SetStatusCondition(&cluster.Status.Conditions, metav1.Condition{Type: operatorv1alpha1.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: "x"})
	meta.SetStatusCondition(&cluster.Status.Conditions, metav1.Condition{Type: operatorv1alpha1.ConditionTypeReachable, Status: metav1.ConditionTrue, Reason: "x"})

	finished := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	app := &unstructured.Unstructured{Object: map[string]any{
		"status": map[string]any{
			"operationState": map[string]any{"finishedAt": finished.Format(time.RFC3339)},
		},
	}}

	(&Reconciler{}).recordClusterMetrics(cluster, app)
	t.Cleanup(func() { metrics.DeleteCluster(testNamespace, "metrics-c1") })

	if got := testutil.ToFloat64(metrics.ClusterReady.WithLabelValues(testNamespace, "metrics-c1")); got != 0 {
		t.Errorf("cluster_ready = %v, want 0", got)
	}
	if got := testutil.ToFloat64(metrics.ClusterReachable.WithLabelValues(testNamespace, "metrics-c1")); got != 1 {
		t.Errorf("cluster_reachable = %v, want 1", got)
	}
	if got := testutil.ToFloat64(metrics.ClusterArgoCDLastSync.WithLabelValues(testNamespace, "metrics-c1")); got != float64(finished.Unix()) {
		t.Errorf("last sync = %v, want %v", got, finished.Unix())
	}
}

func TestFirstError(t *testing.T) {
	a, b := errors.New("a"), errors.New("b")
	if err := firstError(nil, a, b); err != a { //nolint:errorlint // identity check on purpose
		t.Fatalf("got %v, want a", err)
	}
	if err := firstError(nil, nil); err != nil {
		t.Fatalf("got %v, want nil", err)
	}
}

// Talos failures are reported on Ready with their own reason, even when the message mentions a
// missing object (which would otherwise be classified as a connection Secret problem).
func TestClassifyTalosError(t *testing.T) {
	res := talosError(errors.New(`secrets "c1-kubeconfig" not found`))
	condType, reason := classifyReconcileError(res.Err)
	if condType != operatorv1alpha1.ConditionTypeReady || reason != operatorv1alpha1.ReasonTalosManagerFailed {
		t.Fatalf("got %s/%s, want Ready/%s", condType, reason, operatorv1alpha1.ReasonTalosManagerFailed)
	}
	if talosError(nil).Err != nil {
		t.Fatal("talosError(nil) must not report an error")
	}
}
