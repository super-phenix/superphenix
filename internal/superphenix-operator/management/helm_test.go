package management

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/super-phenix/superphenix/pkg/argocd"
)

// fakeHelmInstaller records UpgradeInstall calls and returns Err.
type fakeHelmInstaller struct {
	mu    sync.Mutex
	Err   error
	calls []HelmRelease
}

func (f *fakeHelmInstaller) UpgradeInstall(_ context.Context, req HelmRelease) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, req)
	return f.Err
}

// Calls returns the releases passed to UpgradeInstall so far.
func (f *fakeHelmInstaller) Calls() []HelmRelease {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]HelmRelease(nil), f.calls...)
}

func TestChartReference(t *testing.T) {
	tests := []struct {
		name, repoURL, chart string
		wantName, wantRepo   string
	}{
		{"http repository", "https://argoproj.github.io/argo-helm", "argo-cd", "argo-cd", "https://argoproj.github.io/argo-helm"},
		{"oci registry", "oci://ghcr.io/argoproj/argo-helm", "argo-cd", "oci://ghcr.io/argoproj/argo-helm/argo-cd", ""},
		{"oci registry with trailing slash", "oci://ghcr.io/argoproj/argo-helm/", "argo-cd", "oci://ghcr.io/argoproj/argo-helm/argo-cd", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, repo := chartReference(tt.repoURL, tt.chart)
			if name != tt.wantName || repo != tt.wantRepo {
				t.Errorf("chartReference(%q, %q) = (%q, %q), want (%q, %q)", tt.repoURL, tt.chart, name, repo, tt.wantName, tt.wantRepo)
			}
		})
	}
}

func TestReconcilerHelmDefaultsToSDK(t *testing.T) {
	if _, ok := (&Reconciler{}).helm().(SDKHelmInstaller); !ok {
		t.Fatal("a nil Helm field should default to SDKHelmInstaller")
	}
	fake := &fakeHelmInstaller{}
	if got := (&Reconciler{Helm: fake}).helm(); got != fake {
		t.Fatalf("helm() = %v, want the injected installer", got)
	}
}

var _ = Describe("Management Controller Helm installation", func() {
	ctx := context.Background()

	createNamespace := func(name string) {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })
	}

	createArgoCDApplication := func(namespace string) {
		app := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata":   map[string]any{"name": ArgoCDApp, "namespace": namespace},
			"spec": map[string]any{
				"project": "default",
				"source": map[string]any{
					"repoURL":        "https://argoproj.github.io/argo-helm",
					"targetRevision": "7.7.12",
					"chart":          "argo-cd",
				},
				"destination": map[string]any{"name": "in-cluster", "namespace": namespace},
			},
		}}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
	}

	getArgoCDApplication := func(namespace string) error {
		app := &unstructured.Unstructured{}
		app.SetGroupVersionKind(argocd.ApplicationGVK)
		return k8sClient.Get(ctx, types.NamespacedName{Name: ArgoCDApp, Namespace: namespace}, app)
	}

	It("should return a wrapped error when the Helm install fails", func() {
		const argoNamespace = "argocd-helm-fail-1"
		createNamespace(argoNamespace)

		installErr := errors.New("boom")
		helm := &fakeHelmInstaller{Err: installErr}
		r := &Reconciler{
			Client:             k8sClient,
			Scheme:             k8sClient.Scheme(),
			OperatorNamespace:  argoNamespace,
			ArgoCDChartURL:     "https://argoproj.github.io/argo-helm",
			ArgoCDChartVersion: "7.7.12",
			Helm:               helm,
		}

		err := r.reconcileManagementArgoCD(ctx)
		Expect(err).To(MatchError(installErr))
		Expect(err.Error()).To(ContainSubstring("failed to ensure initial ArgoCD install"))
		Expect(helm.Calls()).To(HaveLen(1))

		By("Not handing ArgoCD over to itself after a failed install")
		Expect(apierrors.IsNotFound(getArgoCDApplication(argoNamespace))).To(BeTrue())
	})

	It("should requeue after a minute without error when the Helm install fails", func() {
		const argoNamespace = "argocd-helm-fail-2"
		const cmName = "argocd-helm-fail-values"
		createNamespace(argoNamespace)

		r := &Reconciler{
			Client:              k8sClient,
			Scheme:              k8sClient.Scheme(),
			OperatorNamespace:   argoNamespace,
			ValuesConfigMapName: cmName,
			Helm:                &fakeHelmInstaller{Err: errors.New("boom")},
		}

		res, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: cmName, Namespace: argoNamespace}})
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(Equal(time.Minute))
	})

	It("should skip the Helm install when ArgoCD is already self-managed", func() {
		const argoNamespace = "argocd-helm-skip"
		createNamespace(argoNamespace)
		createArgoCDApplication(argoNamespace)

		helm := &fakeHelmInstaller{Err: errors.New("must not be called")}
		r := &Reconciler{
			Client:             k8sClient,
			Scheme:             k8sClient.Scheme(),
			OperatorNamespace:  argoNamespace,
			ArgoCDChartURL:     "https://argoproj.github.io/argo-helm",
			ArgoCDChartVersion: "7.7.12",
			Helm:               helm,
		}

		Expect(r.reconcileManagementArgoCD(ctx)).To(Succeed())
		Expect(helm.Calls()).To(BeEmpty())
		Expect(getArgoCDApplication(argoNamespace)).To(Succeed())
	})

	It("should install with Helm and delete the existing Application in CNI-less mode", func() {
		const argoNamespace = "argocd-helm-no-cni"
		createNamespace(argoNamespace)
		createArgoCDApplication(argoNamespace)

		helm := &fakeHelmInstaller{}
		r := &Reconciler{
			Client:             k8sClient,
			Scheme:             k8sClient.Scheme(),
			OperatorNamespace:  argoNamespace,
			ArgoCDChartURL:     "https://argoproj.github.io/argo-helm",
			ArgoCDChartVersion: "7.7.12",
			InstallWithoutCNI:  true,
			Helm:               helm,
		}

		Expect(r.reconcileManagementArgoCD(ctx)).To(Succeed())
		Expect(helm.Calls()).To(HaveLen(1))
		Expect(apierrors.IsNotFound(getArgoCDApplication(argoNamespace))).To(BeTrue())
	})

	It("should install with Helm in CNI-less mode before the Application CRD exists", func() {
		const argoNamespace = "argocd-helm-no-crd"
		createNamespace(argoNamespace)

		noCRD := noApplicationCRDClient{Client: k8sClient}
		helm := &fakeHelmInstaller{}
		r := &Reconciler{
			Client:             noCRD,
			Scheme:             k8sClient.Scheme(),
			OperatorNamespace:  argoNamespace,
			ArgoCDChartURL:     "https://argoproj.github.io/argo-helm",
			ArgoCDChartVersion: "7.7.12",
			InstallWithoutCNI:  true,
			Helm:               helm,
		}

		Expect(r.reconcileManagementArgoCD(ctx)).To(Succeed())
		Expect(helm.Calls()).To(HaveLen(1))
	})

	It("should pass the release settings and merged values to the installer", func() {
		const argoNamespace = "argocd-helm-values"
		const cmName = "argocd-helm-values-cm"
		createNamespace(argoNamespace)

		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: cmName, Namespace: argoNamespace},
			Data:       map[string]string{ConfigMapKeyArgoCD: "server:\n  service:\n    type: LoadBalancer"},
		}
		Expect(k8sClient.Create(ctx, cm)).To(Succeed())

		defaultPath := filepath.Join(GinkgoT().TempDir(), "default.yaml")
		Expect(os.WriteFile(defaultPath, []byte("server:\n  service:\n    type: ClusterIP\n  replicas: 1"), 0o644)).To(Succeed())

		helm := &fakeHelmInstaller{}
		r := &Reconciler{
			Client:              k8sClient,
			Scheme:              k8sClient.Scheme(),
			OperatorNamespace:   argoNamespace,
			ValuesConfigMapName: cmName,
			ArgoCDDefaultConfig: defaultPath,
			ArgoCDChartURL:      "oci://registry.example/charts",
			ArgoCDChartVersion:  "9.9.9",
			InstallWithoutCNI:   true,
			Helm:                helm,
		}

		Expect(r.reconcileManagementArgoCD(ctx)).To(Succeed())
		Expect(helm.Calls()).To(HaveLen(1))
		req := helm.Calls()[0]
		Expect(req.Name).To(Equal(ArgoCDApp))
		Expect(req.Namespace).To(Equal(argoNamespace))
		Expect(req.RepoURL).To(Equal("oci://registry.example/charts"))
		Expect(req.Chart).To(Equal("argo-cd"))
		Expect(req.Version).To(Equal("9.9.9"))
		Expect(req.MaxHistory).To(Equal(argoCDHelmMaxHistory))

		want, err := r.mergeArgoCDValues(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(req.Values).To(Equal(want))
		Expect(req.Values).To(HaveKeyWithValue("server", map[string]any{
			"service":  map[string]any{"type": "LoadBalancer"},
			"replicas": float64(1),
		}))
	})
})

// noApplicationCRDClient behaves as if the ArgoCD Application CRD was not installed.
type noApplicationCRDClient struct {
	client.Client
}

func (c noApplicationCRDClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if u, ok := obj.(*unstructured.Unstructured); ok && u.GroupVersionKind() == argocd.ApplicationGVK {
		return &meta.NoKindMatchError{GroupKind: argocd.ApplicationGVK.GroupKind()}
	}
	return c.Client.Get(ctx, key, obj, opts...)
}
