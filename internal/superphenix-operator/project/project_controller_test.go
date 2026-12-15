package project

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	argov1alpha1 "github.com/argoproj/argo-cd/v3/pkg/apis/application/v1alpha1"
	"github.com/google/uuid"
	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	"github.com/super-phenix/superphenix/internal/superphenix-operator/apiclient/apiclienttest"
	"github.com/super-phenix/superphenix/pkg/argocd"
	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

const (
	testProjectID = "6ba7b810-9dad-41d1-80b4-00c04fd430c8"
	testOrgaID    = "6ba7b811-9dad-41d1-80b4-00c04fd430c8"
)

func newTestReconciler(t *testing.T, objects ...client.Object) *Reconciler {
	t.Helper()

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := operatorv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := argov1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	return &Reconciler{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).WithStatusSubresource(&operatorv1alpha1.Project{}).Build(),
		Scheme: scheme,
		// Same namespace as newTestProject, as in production.
		OperatorNamespace: "spx",
		PlatformConfigMap: "platform",
	}
}

func newTestProject() *operatorv1alpha1.Project {
	return &operatorv1alpha1.Project{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sample-project",
			Namespace: "spx",
			UID:       types.UID("project-uid"),
		},
		Spec: operatorv1alpha1.ProjectSpec{
			ProjectID: testProjectID,
		},
	}
}

func TestEnsureRepositorySecretAndCredentialRotation(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Spec.GitOps = &operatorv1alpha1.ProjectGitOpsSpec{
		ValuesLocation: &operatorv1alpha1.ProjectValuesLocationSpec{
			RepoURL: "https://example.test/values.git",
			Credentials: &operatorv1alpha1.ProjectGitCredentialsSpec{
				Username:           "git-user",
				Password:           "old-password",
				Insecure:           true,
				ForceHttpBasicAuth: true,
				EnableLfs:          true,
				SshPrivateKey:      "private-key",
			},
		},
	}
	r := newTestReconciler(t)
	r.OperatorNamespace = "superphenix-operator"

	if err := r.ensureRepositorySecret(ctx, project, project.Spec.GitOps.ValuesLocation); err != nil {
		t.Fatal(err)
	}
	// ArgoCD only reads repository Secrets from its own (the operator) namespace.
	key := types.NamespacedName{Name: "repository-" + project.Spec.ProjectID, Namespace: r.OperatorNamespace}
	secret := &corev1.Secret{}
	if err := r.Get(ctx, key, secret); err != nil {
		t.Fatal(err)
	}
	if secret.Labels[repositorySecretTypeLabel] != "repository" {
		t.Fatalf("expected repository type label, got %q", secret.Labels[repositorySecretTypeLabel])
	}
	// Only the operator deletes it: no finalizer to get stuck on, no owner reference for GC to act on.
	if len(secret.Finalizers) != 0 || len(secret.OwnerReferences) != 0 {
		t.Fatalf("expected no finalizers nor owner references, got %v / %#v", secret.Finalizers, secret.OwnerReferences)
	}
	for key, want := range map[string]string{
		"url":                "https://example.test/values.git",
		"username":           "git-user",
		"password":           "old-password",
		"insecure":           "true",
		"forceHttpBasicAuth": "true",
		"enableLfs":          "true",
		"sshPrivateKey":      "private-key",
	} {
		if got := string(secret.Data[key]); got != want {
			t.Errorf("secret data[%q] = %q, want %q", key, got, want)
		}
	}

	project.Spec.GitOps.ValuesLocation.RepoURL = "https://example.test/new-values.git"
	project.Spec.GitOps.ValuesLocation.Credentials.Password = "new-password"
	if err := r.ensureRepositorySecret(ctx, project, project.Spec.GitOps.ValuesLocation); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, key, secret); err != nil {
		t.Fatal(err)
	}
	if got := string(secret.Data["password"]); got != "new-password" {
		t.Fatalf("rotated password = %q, want new-password", got)
	}
	if got := string(secret.Data["url"]); got != "https://example.test/new-values.git" {
		t.Fatalf("updated repository URL = %q, want https://example.test/new-values.git", got)
	}
}

func TestEnsureArgoApplicationSources(t *testing.T) {
	tests := []struct {
		name            string
		valuesLocation  *operatorv1alpha1.ProjectValuesLocationSpec
		wantMultiSource bool
		wantSourceCount int
		wantTargetRev   string
		wantValuesRoot  string
	}{
		{
			name: "with values repository",
			valuesLocation: &operatorv1alpha1.ProjectValuesLocationSpec{
				RepoURL:        "https://example.test/values.git",
				TargetRevision: "release-1",
			},
			wantMultiSource: true,
			wantSourceCount: 2,
			wantTargetRev:   "release-1",
			wantValuesRoot:  "$values",
		},
		{
			name: "with values repository at its root",
			valuesLocation: &operatorv1alpha1.ProjectValuesLocationSpec{
				RepoURL: "https://example.test/values.git",
			},
			wantMultiSource: true,
			wantSourceCount: 2,
			wantTargetRev:   "HEAD",
			wantValuesRoot:  "$values",
		},
		{
			name:            "without values repository",
			wantSourceCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			project := newTestProject()
			if tt.valuesLocation != nil {
				project.Spec.GitOps = &operatorv1alpha1.ProjectGitOpsSpec{ValuesLocation: tt.valuesLocation}
			}
			r := newTestReconciler(t)
			key := types.NamespacedName{Name: "gitops-project", Namespace: "spx-project"}
			location := manifestLocation{RepoURL: "https://example.test/chart.git", Path: "./chart", TargetRevision: "main"}
			if err := r.ensureArgoApplication(ctx, project, key, location, []byte(`{"superphenix":{"namespace":"ns"}}`)); err != nil {
				t.Fatal(err)
			}

			app := &argov1alpha1.Application{}
			if err := r.Get(ctx, key, app); err != nil {
				t.Fatal(err)
			}
			if !containsFinalizer(app.Finalizers, argocd.ResourcesFinalizer) {
				t.Fatalf("expected Argo CD resource finalizer, got %v", app.Finalizers)
			}
			if app.Spec.SyncPolicy != nil {
				t.Fatalf("expected no automated sync, got %#v", app.Spec.SyncPolicy)
			}
			chart := app.Spec.Source
			if tt.wantMultiSource {
				chart = &app.Spec.Sources[0]
			}
			if chart == nil || chart.Helm == nil || chart.Helm.ValuesObject == nil || string(chart.Helm.ValuesObject.Raw) != `{"superphenix":{"namespace":"ns"}}` {
				t.Fatalf("expected the platform values in valuesObject, got %#v", chart)
			}
			if chart.Path != "./chart" || chart.Chart != "" || chart.Helm.Values != "" || len(chart.Helm.Parameters) != 0 {
				t.Fatalf("unexpected chart source: %#v", chart)
			}
			if tt.wantMultiSource {
				if app.Spec.Source != nil || len(app.Spec.Sources) != tt.wantSourceCount {
					t.Fatalf("expected %d sources and no singular source, got source=%#v sources=%#v", tt.wantSourceCount, app.Spec.Source, app.Spec.Sources)
				}
				helm := app.Spec.Sources[0].Helm
				if helm == nil || !helm.IgnoreMissingValueFiles || len(helm.ValueFiles) != 2 || helm.ValueFiles[0] != tt.wantValuesRoot+"/**/*.yaml" || helm.ValueFiles[1] != tt.wantValuesRoot+"/**/*.yml" {
					t.Fatalf("unexpected Helm values configuration: %#v", helm)
				}
				if app.Spec.Sources[1].Ref != "values" || app.Spec.Sources[1].RepoURL != tt.valuesLocation.RepoURL || app.Spec.Sources[1].TargetRevision != tt.wantTargetRev || app.Spec.Sources[1].Path != "" {
					t.Fatalf("unexpected values source: %#v", app.Spec.Sources[1])
				}
			} else if app.Spec.Source == nil || len(app.Spec.Sources) != 0 {
				t.Fatalf("expected a chart-only singular source, got source=%#v sources=%#v", app.Spec.Source, app.Spec.Sources)
			}
		})
	}
}

func TestProjectDeletionWaitsForGitOpsApplication(t *testing.T) {
	for _, deleting := range []bool{false, true} {
		name := "existing"
		if deleting {
			name = "deleting"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			project := newTestProject()
			project.Finalizers = []string{FinalizerName}
			deletionTimestamp := metav1.NewTime(time.Now())
			project.DeletionTimestamp = &deletionTimestamp
			projectSPXID := spxId.ToSPXID(project.Spec.ProjectID)
			app := &argov1alpha1.Application{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "gitops-" + projectSPXID,
					Namespace:  projectSPXID,
					Finalizers: []string{argocd.ResourcesFinalizer},
				},
			}
			if deleting {
				app.DeletionTimestamp = &deletionTimestamp
			}
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      repositorySecretName(project),
					Namespace: project.Namespace,
				},
				Data: map[string][]byte{"url": []byte("https://example.test/values.git")},
			}
			r := newTestReconciler(t, project, secret, app)

			stop, result, err := r.reconcileFinalizers(ctx, project)
			if err != nil {
				t.Fatal(err)
			}
			if !stop || result.RequeueAfter == 0 {
				t.Fatalf("expected project deletion to wait for GitOps Application, got stop=%t result=%#v", stop, result)
			}
			stored := &corev1.Secret{}
			if err := r.Get(ctx, types.NamespacedName{Name: secret.Name, Namespace: secret.Namespace}, stored); err != nil {
				t.Fatal(err)
			}
			if !stored.DeletionTimestamp.IsZero() {
				t.Fatal("repository Secret was deleted while the GitOps Application still exists")
			}
		})
	}
}

func TestProjectDeletionDeletesSecretAfterGitOpsApplicationIsGone(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Finalizers = []string{FinalizerName}
	deletionTimestamp := metav1.NewTime(time.Now())
	project.DeletionTimestamp = &deletionTimestamp
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      repositorySecretName(project),
			Namespace: project.Namespace,
		},
		Data: map[string][]byte{"url": []byte("https://example.test/values.git")},
	}
	unrelatedApplication := &argov1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: "argocd"},
		Spec: argov1alpha1.ApplicationSpec{
			Sources: []argov1alpha1.ApplicationSource{{RepoURL: "https://example.test/values.git", Ref: "values"}},
		},
	}
	r := newTestReconciler(t, project, secret, unrelatedApplication)

	stop, result, err := r.reconcileFinalizers(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	if !stop || result.RequeueAfter == 0 {
		t.Fatalf("expected project deletion to wait for Secret deletion, got stop=%t result=%#v", stop, result)
	}
	err = r.Get(ctx, types.NamespacedName{Name: secret.Name, Namespace: secret.Namespace}, &corev1.Secret{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("expected repository Secret to be deleted after GitOps Application disappeared, got err=%v", err)
	}

	// Next pass confirms the Secret is gone and releases the project.
	stop, result, err = r.reconcileFinalizers(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	if !stop || result.RequeueAfter != 0 {
		t.Fatalf("expected project deletion to complete, got stop=%t result=%#v", stop, result)
	}
}

func TestProjectDeletionRecreatesLostSecretWhileApplicationExists(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Finalizers = []string{FinalizerName}
	now := metav1.NewTime(time.Now())
	project.DeletionTimestamp = &now
	project.Spec.GitOps = &operatorv1alpha1.ProjectGitOpsSpec{
		ValuesLocation: &operatorv1alpha1.ProjectValuesLocationSpec{RepoURL: "https://example.test/values.git"},
	}
	projectSPXID := spxId.ToSPXID(project.Spec.ProjectID)
	app := &argov1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "gitops-" + projectSPXID,
			Namespace:         projectSPXID,
			DeletionTimestamp: &now,
			Finalizers:        []string{argocd.ResourcesFinalizer},
		},
	}
	r := newTestReconciler(t, project, app)

	if _, _, err := r.reconcileFinalizers(ctx, project); err != nil {
		t.Fatal(err)
	}
	stored := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Name: repositorySecretName(project), Namespace: project.Namespace}, stored); err != nil {
		t.Fatalf("expected lost repository Secret to be recreated while the Application exists: %v", err)
	}
	if got := string(stored.Data["url"]); got != "https://example.test/values.git" {
		t.Fatalf("recreated Secret url = %q", got)
	}
}

func TestFindProjectsForSecret(t *testing.T) {
	project := newTestProject()
	other := newTestProject()
	other.Name = "other-project"
	other.Spec.ProjectID = "6ba7b812-9dad-41d1-80b4-00c04fd430c8"
	r := newTestReconciler(t, project, other)
	r.OperatorNamespace = project.Namespace

	secretMeta := func(name, namespace string) client.Object {
		return &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	}

	requests := r.findProjectsForSecret(context.Background(), secretMeta(repositorySecretName(project), project.Namespace))
	if len(requests) != 1 || requests[0].Name != project.Name || requests[0].Namespace != project.Namespace {
		t.Fatalf("expected a request for %s, got %v", project.Name, requests)
	}
	for _, obj := range []client.Object{
		secretMeta("unrelated", project.Namespace),
		secretMeta(repositorySecretName(project), "spx-elsewhere"),
		secretMeta("repository-unknown", project.Namespace),
	} {
		if requests := r.findProjectsForSecret(context.Background(), obj); len(requests) != 0 {
			t.Fatalf("expected no request for %s/%s, got %v", obj.GetNamespace(), obj.GetName(), requests)
		}
	}
}

func TestRepositorySecretRequiresOperatorNamespace(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	valuesLocation := &operatorv1alpha1.ProjectValuesLocationSpec{RepoURL: "https://example.test/values.git"}
	r := newTestReconciler(t, project)
	r.OperatorNamespace = ""

	if err := r.ensureRepositorySecret(ctx, project, valuesLocation); err == nil {
		t.Fatal("expected an error without an operator namespace")
	}
	secrets := &corev1.SecretList{}
	if err := r.List(ctx, secrets); err != nil {
		t.Fatal(err)
	}
	if len(secrets.Items) != 0 {
		t.Fatalf("expected no Secret to be created outside the operator namespace, got %d", len(secrets.Items))
	}
	// Nothing can have been created, so deletion must not block.
	if remaining, err := r.deleteRepositorySecret(ctx, project); remaining != nil || err != nil {
		t.Fatalf("expected deletion to be a no-op, got remaining=%v err=%v", remaining, err)
	}
}

func TestRepositorySecretNameIsStableForProject(t *testing.T) {
	project := newTestProject()
	if got, want := repositorySecretName(project), "repository-"+project.Spec.ProjectID; got != want {
		t.Fatalf("repository Secret name = %q, want %q", got, want)
	}
}

func TestProjectDeletionCompletesWhenRepositorySecretIsAbsent(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Finalizers = []string{FinalizerName}
	project.DeletionTimestamp = func() *metav1.Time { now := metav1.NewTime(time.Now()); return &now }()
	r := newTestReconciler(t, project)

	stop, result, err := r.reconcileFinalizers(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	if !stop || result.RequeueAfter != 0 {
		t.Fatalf("expected project deletion to complete without a repository Secret, got stop=%t result=%#v", stop, result)
	}
	stored := &operatorv1alpha1.Project{}
	err = r.Get(ctx, types.NamespacedName{Name: project.Name, Namespace: project.Namespace}, stored)
	if err == nil && containsFinalizer(stored.Finalizers, FinalizerName) {
		t.Fatalf("expected project finalizer to be removed, got %v", stored.Finalizers)
	}
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
}

func containsFinalizer(finalizers []string, name string) bool {
	return slices.Contains(finalizers, name)
}

func storedCondition(t *testing.T, r *Reconciler, project *operatorv1alpha1.Project, condType string) *metav1.Condition {
	t.Helper()
	stored := &operatorv1alpha1.Project{}
	if err := r.Get(context.Background(), types.NamespacedName{Name: project.Name, Namespace: project.Namespace}, stored); err != nil {
		t.Fatal(err)
	}
	return meta.FindStatusCondition(stored.Status.Conditions, condType)
}

func TestProjectDeletionReportsApplicationDeletionError(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Finalizers = []string{FinalizerName}
	now := metav1.NewTime(time.Now())
	project.DeletionTimestamp = &now
	projectSPXID := spxId.ToSPXID(project.Spec.ProjectID)
	app := &argov1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "gitops-" + projectSPXID,
			Namespace:         projectSPXID,
			DeletionTimestamp: &now,
			Finalizers:        []string{argocd.ResourcesFinalizer},
		},
		Status: argov1alpha1.ApplicationStatus{
			Conditions: []argov1alpha1.ApplicationCondition{
				{Type: argov1alpha1.ApplicationConditionDeletionError, Message: "forbidden: cannot delete pods"},
			},
		},
	}
	r := newTestReconciler(t, project, app)

	if _, _, err := r.reconcileFinalizers(ctx, project); err != nil {
		t.Fatal(err)
	}
	deleting := storedCondition(t, r, project, operatorv1alpha1.ConditionTypeDeleting)
	if deleting == nil || deleting.Status != metav1.ConditionTrue || deleting.Reason != operatorv1alpha1.ReasonWaitingForApplication {
		t.Fatalf("unexpected Deleting condition: %#v", deleting)
	}
	if !strings.Contains(deleting.Message, "forbidden: cannot delete pods") {
		t.Fatalf("expected Argo CD deletion error in message, got %q", deleting.Message)
	}
	gitops := storedCondition(t, r, project, operatorv1alpha1.ConditionTypeGitOpsReady)
	if gitops == nil || gitops.Status != metav1.ConditionFalse || gitops.Reason != operatorv1alpha1.ReasonGitOpsProjectDeleting {
		t.Fatalf("unexpected GitOpsReady condition: %#v", gitops)
	}
}

func TestProjectDeletionReportsBlockedRepositorySecret(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Finalizers = []string{FinalizerName}
	now := metav1.NewTime(time.Now())
	project.DeletionTimestamp = &now
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:       repositorySecretName(project),
			Namespace:  project.Namespace,
			Finalizers: []string{"example.com/other"},
		},
	}
	r := newTestReconciler(t, project, secret)

	for range 2 {
		stop, result, err := r.reconcileFinalizers(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		if !stop || result.RequeueAfter == 0 {
			t.Fatalf("expected deletion to wait on the blocked Secret, got stop=%t result=%#v", stop, result)
		}
	}
	deleting := storedCondition(t, r, project, operatorv1alpha1.ConditionTypeDeleting)
	if deleting == nil || deleting.Reason != operatorv1alpha1.ReasonWaitingForRepositorySecret {
		t.Fatalf("unexpected Deleting condition: %#v", deleting)
	}
	if !strings.Contains(deleting.Message, "example.com/other") {
		t.Fatalf("expected the blocking finalizer in message, got %q", deleting.Message)
	}
}

func TestReconcileGitOpsSetsGitOpsReady(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Spec.OrganizationRef.Name = "org"
	project.Spec.GitOps = &operatorv1alpha1.ProjectGitOpsSpec{
		ValuesLocation: &operatorv1alpha1.ProjectValuesLocationSpec{RepoURL: "https://example.test/values.git"},
	}

	org := &operatorv1alpha1.Organization{
		ObjectMeta: metav1.ObjectMeta{Name: "org", Namespace: project.Namespace},
		Spec:       operatorv1alpha1.OrganizationSpec{OrganizationID: "6ba7b811-9dad-41d1-80b4-00c04fd430c8"},
	}
	r := newTestReconciler(t, project, org, platformConfigMap(testPlatform))
	targets := []zoneTarget{{Cluster: "a", Destination: "in-cluster", Version: "0.11.0"}, {Cluster: "unknown", Destination: "unknown"}}
	if err := r.reconcileGitOps(ctx, project, org, targets); err != nil {
		t.Fatal(err)
	}
	appProject := &unstructured.Unstructured{}
	appProject.SetGroupVersionKind(argocd.AppProjectGVK)
	if err := r.Get(ctx, types.NamespacedName{Name: "spx-" + testProjectID, Namespace: r.OperatorNamespace}, appProject); err != nil {
		t.Fatalf("AppProject not created: %v", err)
	}
	if namespaces, _, _ := unstructured.NestedStringSlice(appProject.Object, "spec", "sourceNamespaces"); !slices.Equal(namespaces, []string{"spx-" + testProjectID}) {
		t.Errorf("AppProject source namespaces = %v", namespaces)
	}
	cond := meta.FindStatusCondition(project.Status.Conditions, operatorv1alpha1.ConditionTypeGitOpsReady)
	if cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != operatorv1alpha1.ReasonGitOpsReconciled {
		t.Fatalf("unexpected GitOpsReady condition: %#v", cond)
	}
	if !strings.Contains(cond.Message, repositorySecretName(project)) {
		t.Fatalf("expected repository Secret in message, got %q", cond.Message)
	}
	if !strings.Contains(cond.Message, "unknown (not in the platform configuration)") {
		t.Fatalf("expected the cluster missing from the platform in message, got %q", cond.Message)
	}

	app := &argov1alpha1.Application{}
	if err := r.Get(ctx, gitopsApplicationKey(project), app); err != nil {
		t.Fatal(err)
	}
	spx := decodeHelmValues(t, app.Spec.Sources[0].Helm.ValuesObject.Raw)
	zones, _ := spx["availabilityZones"].([]any)
	if len(zones) != 1 || zones[0].(map[string]any)["name"] != "fr-a" || zones[0].(map[string]any)["destination"] != "in-cluster" {
		t.Errorf("availabilityZones = %v, want the zone of cluster a", spx["availabilityZones"])
	}
}

func TestReconcileGitOpsWithoutPlatform(t *testing.T) {
	for name, tc := range map[string]struct {
		configMap  string
		objects    []client.Object
		wantReason string
	}{
		"no ConfigMap configured": {wantReason: operatorv1alpha1.ReasonPlatformUnavailable},
		"missing ConfigMap":       {configMap: "platform", wantReason: operatorv1alpha1.ReasonPlatformUnavailable},
		"invalid ConfigMap": {configMap: "platform", wantReason: operatorv1alpha1.ReasonPlatformInvalid,
			objects: []client.Object{platformConfigMap("availabilityZones: [{fullName: a}]")}},
	} {
		t.Run(name, func(t *testing.T) {
			project := newTestProject()
			org := boundOrganization()
			r := newTestReconciler(t, append(tc.objects, project, org)...)
			r.PlatformConfigMap = tc.configMap
			if err := r.reconcileGitOps(context.Background(), project, org, nil); err == nil {
				t.Fatal("reconcileGitOps succeeded without a platform")
			}
			cond := meta.FindStatusCondition(project.Status.Conditions, operatorv1alpha1.ConditionTypeGitOpsReady)
			if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != tc.wantReason {
				t.Fatalf("GitOpsReady = %+v, want False/%s", cond, tc.wantReason)
			}
			if err := r.Get(context.Background(), gitopsApplicationKey(project), &argov1alpha1.Application{}); !apierrors.IsNotFound(err) {
				t.Errorf("the Application was created without a platform: %v", err)
			}
		})
	}
}

func TestReconcileOrganization(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Spec.OrganizationRef.Name = "org"
	org := &operatorv1alpha1.Organization{
		ObjectMeta: metav1.ObjectMeta{Name: "org", Namespace: project.Namespace},
		Spec:       operatorv1alpha1.OrganizationSpec{OrganizationID: testOrgaID},
	}

	expectNotBound := func(t *testing.T, r *Reconciler, reason string) {
		t.Helper()
		got, err := r.reconcileOrganization(ctx, project)
		if err != nil || got != nil {
			t.Fatalf("reconcileOrganization() = %v, %v; want nil, nil", got, err)
		}
		bound := meta.FindStatusCondition(project.Status.Conditions, operatorv1alpha1.ConditionTypeBound)
		if bound == nil || bound.Status != metav1.ConditionFalse || bound.Reason != reason {
			t.Fatalf("unexpected Bound condition: %#v", bound)
		}
		gitops := meta.FindStatusCondition(project.Status.Conditions, operatorv1alpha1.ConditionTypeGitOpsReady)
		if gitops == nil || gitops.Reason != operatorv1alpha1.ReasonGitOpsProjectNotBound {
			t.Fatalf("unexpected GitOpsReady condition: %#v", gitops)
		}
	}

	t.Run("missing", func(t *testing.T) {
		expectNotBound(t, newTestReconciler(t, project), "OrganizationNotFound")
	})
	t.Run("not bound", func(t *testing.T) {
		expectNotBound(t, newTestReconciler(t, project, org.DeepCopy()), "OrganizationNotBound")
	})
	t.Run("bound", func(t *testing.T) {
		boundOrg := org.DeepCopy()
		meta.SetStatusCondition(&boundOrg.Status.Conditions, metav1.Condition{
			Type: operatorv1alpha1.ConditionTypeBound, Status: metav1.ConditionTrue, Reason: operatorv1alpha1.ReasonBoundFound,
		})
		got, err := newTestReconciler(t, project, boundOrg).reconcileOrganization(ctx, project)
		if err != nil || got == nil || got.Name != "org" {
			t.Fatalf("reconcileOrganization() = %v, %v; want the Organization", got, err)
		}
	})
}

// boundOrganization returns an Organization bound to testOrgaID, in the namespace of newTestProject.
func boundOrganization() *operatorv1alpha1.Organization {
	return &operatorv1alpha1.Organization{
		ObjectMeta: metav1.ObjectMeta{Name: "org", Namespace: "spx"},
		Spec:       operatorv1alpha1.OrganizationSpec{OrganizationID: testOrgaID},
		Status: operatorv1alpha1.OrganizationStatus{
			Conditions: []metav1.Condition{{
				Type:               operatorv1alpha1.ConditionTypeBound,
				Status:             metav1.ConditionTrue,
				Reason:             operatorv1alpha1.ReasonBoundFound,
				Message:            "bound",
				LastTransitionTime: metav1.Now(),
			}},
		},
	}
}

// newTestAPI returns a fake API knowing the organization of boundOrganization.
func newTestAPI() *apiclienttest.Fake {
	api := &apiclienttest.Fake{}
	api.AddOrganization(adminclient.Organization{ID: testOrgaID, Name: "org"})
	return api
}

func TestReconcileAPIBinding(t *testing.T) {
	tests := []struct {
		name        string
		api         func() *apiclienttest.Fake
		nilAPI      bool
		wantStatus  metav1.ConditionStatus
		wantReason  string
		wantMessage string
	}{
		{
			name: "found",
			api: func() *apiclienttest.Fake {
				f := newTestAPI()
				f.AddProject(adminclient.Project{ID: testProjectID, OrganizationID: testOrgaID, Name: "remote"})
				return f
			},
			wantStatus:  metav1.ConditionTrue,
			wantReason:  operatorv1alpha1.ReasonBoundFound,
			wantMessage: "Project is bound to Superphenix",
		},
		{
			name:        "missing: not created",
			api:         newTestAPI,
			wantStatus:  metav1.ConditionFalse,
			wantReason:  operatorv1alpha1.ReasonBoundNotFound,
			wantMessage: "Project " + testProjectID + " does not exist in the Superphenix organization " + testOrgaID,
		},
		{
			name: "in another organization",
			api: func() *apiclienttest.Fake {
				f := newTestAPI()
				f.AddProject(adminclient.Project{ID: testProjectID, OrganizationID: "another"})
				return f
			},
			wantStatus:  metav1.ConditionFalse,
			wantReason:  operatorv1alpha1.ReasonBoundNotFound,
			wantMessage: "Project " + testProjectID + " does not exist in the Superphenix organization " + testOrgaID,
		},
		{
			name: "not configured",
			api: func() *apiclienttest.Fake {
				f := newTestAPI()
				f.SetConfigured(false)
				return f
			},
			wantStatus:  metav1.ConditionFalse,
			wantReason:  operatorv1alpha1.ReasonAPIUnavailable,
			wantMessage: "superphenix API admin access is not configured",
		},
		{
			name:        "nil API",
			nilAPI:      true,
			wantStatus:  metav1.ConditionFalse,
			wantReason:  operatorv1alpha1.ReasonAPIUnavailable,
			wantMessage: "superphenix API admin access is not configured",
		},
		{
			name: "API error",
			api: func() *apiclienttest.Fake {
				f := newTestAPI()
				f.SetError(&adminclient.Error{Method: "GET", Path: "/p", StatusCode: 500})
				return f
			},
			wantStatus:  metav1.ConditionFalse,
			wantReason:  operatorv1alpha1.ReasonAPIError,
			wantMessage: "superphenix admin API: GET /p: 500 Internal Server Error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestReconciler(t)
			if !tt.nilAPI {
				r.API = tt.api()
			}
			proj := newTestProject()
			proj.Spec.Name = "web"

			bound := r.reconcileAPIBinding(context.Background(), proj, boundOrganization())
			if bound != (tt.wantStatus == metav1.ConditionTrue) {
				t.Errorf("bound = %t, want %s", bound, tt.wantStatus)
			}
			cond := meta.FindStatusCondition(proj.Status.Conditions, operatorv1alpha1.ConditionTypeBound)
			if cond == nil {
				t.Fatal("Bound condition not set")
			}
			if cond.Status != tt.wantStatus || cond.Reason != tt.wantReason || cond.Message != tt.wantMessage {
				t.Errorf("Bound = %s/%s/%q, want %s/%s/%q", cond.Status, cond.Reason, cond.Message, tt.wantStatus, tt.wantReason, tt.wantMessage)
			}
		})
	}
}

func TestReconcileRequeuesWhileAPINotConfigured(t *testing.T) {
	org := boundOrganization()
	project := newTestProject()
	project.Spec.OrganizationRef.Name = org.Name
	r := newTestReconciler(t, org, project)
	api := newTestAPI()
	api.SetConfigured(false)
	r.API = api

	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(project)})
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != 30*time.Second {
		t.Fatalf("RequeueAfter = %v, want 30s", res.RequeueAfter)
	}
	cond := storedCondition(t, r, project, operatorv1alpha1.ConditionTypeBound)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != operatorv1alpha1.ReasonAPIUnavailable {
		t.Fatalf("Bound condition = %+v, want False/%s", cond, operatorv1alpha1.ReasonAPIUnavailable)
	}
	gitOps := storedCondition(t, r, project, operatorv1alpha1.ConditionTypeGitOpsReady)
	if gitOps == nil || gitOps.Reason != operatorv1alpha1.ReasonGitOpsProjectNotBound {
		t.Fatalf("GitOpsReady condition = %+v, want reason %s", gitOps, operatorv1alpha1.ReasonGitOpsProjectNotBound)
	}
}

func decodeHelmValues(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var values map[string]map[string]any
	if err := json.Unmarshal(data, &values); err != nil {
		t.Fatalf("Helm values are not JSON: %v", err)
	}
	return values["superphenix"]
}

func TestPlatformValues(t *testing.T) {
	project := newTestProject()
	project.Spec.GitOps = &operatorv1alpha1.ProjectGitOpsSpec{
		ValuesLocation: &operatorv1alpha1.ProjectValuesLocationSpec{
			RepoURL:     "https://example.test/values.git",
			Credentials: &operatorv1alpha1.ProjectGitCredentialsSpec{Username: "private-user", Password: "private-password"},
		},
	}
	org := boundOrganization()
	org.Spec.Name = "Acme"
	zones := []platformZone{{
		Name: "local", Destination: "in-cluster",
		Products: map[string]platformProduct{"backups": {Chart: &chartConfig{RepoURL: "r", Chart: "sfs-baas", TargetRevision: "1"}}},
	}}

	data, err := helmValues(project, org, zones)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private") {
		t.Errorf("the platform values contain the values repository credentials: %s", data)
	}
	values := decodeHelmValues(t, data)
	want := map[string]any{
		"organization": map[string]any{"id": testOrgaID, "name": "Acme"},
		"project":      map[string]any{"id": testProjectID, "name": project.Name},
		"namespace":    "spx-" + testProjectID,
		"appProject":   "spx-" + testProjectID,
	}
	for key, value := range want {
		if got, _ := json.Marshal(values[key]); string(got) != mustJSON(t, value) {
			t.Errorf("%s = %s, want %s", key, got, mustJSON(t, value))
		}
	}
	if got, _ := values["availabilityZones"].([]any); len(got) != 1 || got[0].(map[string]any)["destination"] != "in-cluster" {
		t.Errorf("availabilityZones = %v", values["availabilityZones"])
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestResolveManifestLocation(t *testing.T) {
	sfsGitops := manifestLocation{RepoURL: DefaultGitOpsRepoURL, Chart: DefaultGitOpsChart, TargetRevision: DefaultGitOpsChartVersion}
	for name, tc := range map[string]struct {
		config   GitOpsConfig
		override *operatorv1alpha1.ProjectManifestLocationSpec
		want     manifestLocation
	}{
		"default": {want: sfsGitops},
		"version": {override: &operatorv1alpha1.ProjectManifestLocationSpec{TargetRevision: "0.3.0"},
			want: manifestLocation{RepoURL: DefaultGitOpsRepoURL, Chart: DefaultGitOpsChart, TargetRevision: "0.3.0"}},
		// [17] Repeating the default repository keeps the default chart.
		"default repository repeated": {override: &operatorv1alpha1.ProjectManifestLocationSpec{RepoURL: DefaultGitOpsRepoURL}, want: sfsGitops},
		"git repository": {override: &operatorv1alpha1.ProjectManifestLocationSpec{RepoURL: "https://git.test/charts.git", Path: "sfs-gitops", TargetRevision: "main"},
			want: manifestLocation{RepoURL: "https://git.test/charts.git", Path: "sfs-gitops", TargetRevision: "main"}},
		"git repository root": {override: &operatorv1alpha1.ProjectManifestLocationSpec{RepoURL: "https://git.test/charts.git"},
			want: manifestLocation{RepoURL: "https://git.test/charts.git", Path: ".", TargetRevision: "HEAD"}},
		"other chart repository": {override: &operatorv1alpha1.ProjectManifestLocationSpec{RepoURL: "registry.test/charts", Chart: "my-gitops", TargetRevision: "1.0.0"},
			want: manifestLocation{RepoURL: "registry.test/charts", Chart: "my-gitops", TargetRevision: "1.0.0"}},
		// [18] Operator configurations written before the sfs-gitops default keep their Git source.
		"configured git repository": {config: GitOpsConfig{RepoURL: "https://git.test/gitops.git", Path: "./chart", TargetRevision: "main"},
			want: manifestLocation{RepoURL: "https://git.test/gitops.git", Path: "./chart", TargetRevision: "main"}},
		"configured git repository root": {config: GitOpsConfig{RepoURL: "https://git.test/gitops.git"},
			want: manifestLocation{RepoURL: "https://git.test/gitops.git", Path: ".", TargetRevision: "HEAD"}},
		"configured chart version": {config: GitOpsConfig{TargetRevision: "0.2.5"},
			want: manifestLocation{RepoURL: DefaultGitOpsRepoURL, Chart: DefaultGitOpsChart, TargetRevision: "0.2.5"}},
	} {
		t.Run(name, func(t *testing.T) {
			project := newTestProject()
			if tc.override != nil {
				project.Spec.GitOps = &operatorv1alpha1.ProjectGitOpsSpec{ManifestLocation: tc.override}
			}
			r := &Reconciler{GitOpsConfig: tc.config}
			if got := r.resolveManifestLocation(project); got != tc.want {
				t.Errorf("location = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestSfsGitopsRendersThePlatformValues renders the sfs-gitops chart of this repository with the
// platform values the operator builds, as Argo CD would: they replace the platform values a
// values repository could set.
func TestSfsGitopsRendersThePlatformValues(t *testing.T) {
	app := renderKaaSApplication(t, "0.11.0")
	eid := spxId.ToSPXID(uuid.NewSHA1(uuid.MustParse(testProjectID), []byte("k1")).String())
	if app.Name != "kaas-"+eid || app.Spec.Project != "spx-"+testProjectID ||
		app.Spec.Destination.Name != "in-cluster" || app.Spec.Destination.Namespace != "spx-"+testProjectID {
		t.Errorf("unexpected Application %s: project %q, destination %+v", app.Name, app.Spec.Project, app.Spec.Destination)
	}
	if source := app.Spec.Source; source.Chart != "sfs-kaas" || source.TargetRevision != "0.11.0" {
		t.Errorf("source = %+v, want the chart of the 0.11.0 profile", source)
	}
	if enforced := app.Spec.Source.Helm.ValuesObject; enforced == nil || !strings.Contains(string(enforced.Raw), `"default":"spx-a.default"`) {
		t.Errorf("the values of the zone are not enforced: %v", enforced)
	}
}

// TestSfsGitopsDeploysTheChartOfTheVersion checks that the chart a Superphenix version profile gives a
// Kubernetes version reaches the Application of the cluster.
func TestSfsGitopsDeploysTheChartOfTheVersion(t *testing.T) {
	source := renderKaaSApplication(t, "0.10.0").Spec.Source
	if source.RepoURL != "git.test/kaas.git" || source.Path != "." || source.Chart != "" || source.TargetRevision != "main" {
		t.Errorf("source = %+v, want the chart of v1.35.5 in the 0.10.0 profile", source)
	}
}

// renderKaaSApplication renders the sfs-gitops chart of this repository with the platform values the
// operator builds from testPlatform, for a cluster a running spxVersion, as Argo CD would: they
// replace the platform values a values repository could set. It returns the Application of a
// v1.35.5 cluster.
func renderKaaSApplication(t *testing.T, spxVersion string) argov1alpha1.Application {
	t.Helper()
	project := newTestProject()
	platform, err := parsePlatformConfig(testPlatform)
	if err != nil {
		t.Fatal(err)
	}
	zones, _ := platform.zones(testOrgaID, []zoneTarget{{Cluster: "a", Destination: "in-cluster", Version: spxVersion}})
	data, err := helmValues(project, boundOrganization(), zones)
	if err != nil {
		t.Fatal(err)
	}
	spx := decodeHelmValues(t, data)

	ch, err := loader.Load("../../../components/dependencies/sfs-gitops")
	if err != nil {
		t.Fatalf("load sfs-gitops chart: %v", err)
	}
	values := chartutil.CoalesceTables(map[string]any{"superphenix": spx}, map[string]any{
		"superphenix": map[string]any{"appProject": "default"},
		"kubernetes":  map[string]any{"k1": map[string]any{"location": "fr-a", "kubeVersion": "v1.35.5"}},
	})
	renderValues, err := chartutil.ToRenderValues(ch, values, chartutil.ReleaseOptions{
		Name: "gitops", Namespace: "spx-" + testProjectID, Revision: 1, IsInstall: true,
	}, chartutil.DefaultCapabilities)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := (engine.Engine{}).Render(ch, renderValues)
	if err != nil {
		t.Fatalf("render sfs-gitops chart: %v", err)
	}

	var app argov1alpha1.Application
	if err := yaml.Unmarshal([]byte(rendered["sfs-gitops/templates/applications.yaml"]), &app); err != nil {
		t.Fatal(err)
	}
	return app
}
