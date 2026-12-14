package project

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	"github.com/super-phenix/superphenix/internal/superphenix-operator/apiclient"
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
			if err := r.ensureArgoApplication(ctx, project, key, location, "c3B4"); err != nil {
				t.Fatal(err)
			}

			app := &argov1alpha1.Application{}
			if err := r.Get(ctx, key, app); err != nil {
				t.Fatal(err)
			}
			if !containsFinalizer(app.Finalizers, argocd.ResourcesFinalizer) {
				t.Fatalf("expected Argo CD resource finalizer, got %v", app.Finalizers)
			}
			chart := app.Spec.Source
			if tt.wantMultiSource {
				chart = &app.Spec.Sources[0]
			}
			wantParameters := []argov1alpha1.HelmParameter{{Name: "spx", Value: "c3B4", ForceString: true}}
			if chart == nil || chart.Helm == nil || !slices.Equal(chart.Helm.Parameters, wantParameters) {
				t.Fatalf("expected the platform values as the only parameter, got %#v", chart)
			}
			if chart.Path != "./chart" || chart.Chart != "" || chart.Helm.Values != "" {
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
	project.Status.ProjectID = testProjectID
	project.Status.AvailableZones = []operatorv1alpha1.AvailableZoneStatus{{Name: "fr-a", ClusterName: "a", Destination: "in-cluster"}}
	r := newTestReconciler(t, project, org)
	api := newPlatformAPI(adminclient.AvailabilityZone{Name: "local", Destination: "in-cluster"})
	r.API = api
	if err := r.reconcileGitOps(ctx, project, org); err != nil {
		t.Fatal(err)
	}
	if want := []string{org.ID() + "/" + testProjectID}; !slices.Equal(api.ArgoCD, want) {
		t.Errorf("Argo CD projects ensured: %v, want %v", api.ArgoCD, want)
	}
	cond := meta.FindStatusCondition(project.Status.Conditions, operatorv1alpha1.ConditionTypeGitOpsReady)
	if cond == nil || cond.Status != metav1.ConditionTrue || cond.Reason != operatorv1alpha1.ReasonGitOpsReconciled {
		t.Fatalf("unexpected GitOpsReady condition: %#v", cond)
	}
	if !strings.Contains(cond.Message, repositorySecretName(project)) {
		t.Fatalf("expected repository Secret in message, got %q", cond.Message)
	}
}

func TestReconcileOrganization(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Spec.OrganizationRef.Name = "org"
	org := &operatorv1alpha1.Organization{ObjectMeta: metav1.ObjectMeta{Name: "org", Namespace: project.Namespace}}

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
	t.Run("bound without id", func(t *testing.T) {
		boundOrg := org.DeepCopy()
		meta.SetStatusCondition(&boundOrg.Status.Conditions, metav1.Condition{
			Type: operatorv1alpha1.ConditionTypeBound, Status: metav1.ConditionTrue, Reason: operatorv1alpha1.ReasonBoundFound,
		})
		expectNotBound(t, newTestReconciler(t, project, boundOrg), operatorv1alpha1.ReasonOrganizationNotBound)
	})
	t.Run("bound", func(t *testing.T) {
		boundOrg := org.DeepCopy()
		boundOrg.Status.OrganizationID = testOrgaID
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
			OrganizationID: testOrgaID,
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
		wantCreated bool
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
			name:        "created",
			api:         newTestAPI,
			wantStatus:  metav1.ConditionTrue,
			wantReason:  operatorv1alpha1.ReasonBoundCreated,
			wantMessage: "Project was created in Superphenix",
			wantCreated: true,
		},
		{
			name: "id used by another organization",
			api: func() *apiclienttest.Fake {
				f := newTestAPI()
				f.AddProject(adminclient.Project{ID: testProjectID, OrganizationID: "another"})
				return f
			},
			wantStatus:  metav1.ConditionFalse,
			wantReason:  operatorv1alpha1.ReasonIDConflict,
			wantMessage: "Project id " + testProjectID + " is used by another Superphenix organization",
		},
		{
			name:        "organization missing in Superphenix",
			api:         func() *apiclienttest.Fake { return &apiclienttest.Fake{} },
			wantStatus:  metav1.ConditionFalse,
			wantReason:  operatorv1alpha1.ReasonOrganizationNotBound,
			wantMessage: "Organization " + testOrgaID + " does not exist in Superphenix",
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
			var api *apiclienttest.Fake
			if !tt.nilAPI {
				api = tt.api()
				r.API = api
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
			if api == nil {
				return
			}
			if created := len(api.Created) > 0; created != tt.wantCreated {
				t.Errorf("created = %t, want %t", created, tt.wantCreated)
			}
			if tt.wantCreated {
				remote, _ := api.Project(testProjectID)
				if remote != (adminclient.Project{ID: testProjectID, OrganizationID: testOrgaID, Name: "web"}) {
					t.Errorf("created project = %+v", remote)
				}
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

func TestReconcileGeneratesProjectIDAndUsesIt(t *testing.T) {
	ctx := context.Background()
	org := boundOrganization()
	org.Spec.OrganizationID = ""
	project := newTestProject()
	project.Spec.ProjectID = ""
	project.Spec.OrganizationRef.Name = org.Name
	r := newTestReconciler(t, org, project)
	api := newTestAPI()
	r.API = api
	key := client.ObjectKeyFromObject(project)

	res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
	if err != nil {
		t.Fatal(err)
	}
	if res.RequeueAfter != 10*time.Minute {
		t.Fatalf("RequeueAfter = %v, want the resync period", res.RequeueAfter)
	}

	stored := &operatorv1alpha1.Project{}
	if err := r.Get(ctx, key, stored); err != nil {
		t.Fatal(err)
	}
	id := stored.Status.ProjectID
	if _, err := uuid.Parse(id); err != nil {
		t.Fatalf("status.projectID = %q, want a generated uuid", id)
	}
	if stored.Annotations[operatorv1alpha1.RestoreStatusAnnotation] != "true" {
		t.Errorf("annotations = %v, want %s", stored.Annotations, operatorv1alpha1.RestoreStatusAnnotation)
	}
	if len(api.Created) != 1 || api.Created[0] != id {
		t.Fatalf("created = %v, want [%s]", api.Created, id)
	}
	if cond := meta.FindStatusCondition(stored.Status.Conditions, operatorv1alpha1.ConditionTypeGitOpsReady); cond == nil || cond.Status != metav1.ConditionTrue {
		t.Fatalf("GitOpsReady = %+v, want True", cond)
	}

	// The GitOps resources are named after the generated id and the organization status id.
	spxID := spxId.ToSPXID(id)
	app := &argov1alpha1.Application{}
	if err := r.Get(ctx, types.NamespacedName{Name: "gitops-" + spxID, Namespace: spxID}, app); err != nil {
		t.Fatalf("GitOps Application not found: %v", err)
	}
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: spxID}, ns); err != nil {
		t.Fatal(err)
	}
	if got, want := ns.Labels[spxId.SpxLabelOrganizationID], spxId.ToSPXID(testOrgaID); got != want {
		t.Errorf("namespace organization label = %q, want %q", got, want)
	}

	const step = "reconciling again keeps the id"
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(step, err)
	}
	if err := r.Get(ctx, key, stored); err != nil {
		t.Fatal(err)
	}
	if stored.Status.ProjectID != id || len(api.Created) != 1 {
		t.Fatalf("%s: status.projectID = %q, created = %v", step, stored.Status.ProjectID, api.Created)
	}
}

func TestReconcileCreatesAgainAProjectDeletedThroughTheAPI(t *testing.T) {
	ctx := context.Background()
	org := boundOrganization()
	project := newTestProject()
	project.Spec.OrganizationRef.Name = org.Name
	r := newTestReconciler(t, org, project)
	api := newTestAPI()
	api.AddProject(adminclient.Project{ID: testProjectID, OrganizationID: testOrgaID})
	r.API = api
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(project)}

	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if len(api.Created) != 0 {
		t.Fatalf("created = %v, want none for an existing project", api.Created)
	}

	api.DeleteProject(testProjectID)
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.Project(testProjectID); !ok {
		t.Fatal("project was not created again")
	}
	if cond := storedCondition(t, r, project, operatorv1alpha1.ConditionTypeBound); cond == nil || cond.Reason != operatorv1alpha1.ReasonBoundCreated {
		t.Fatalf("Bound = %+v, want %s", cond, operatorv1alpha1.ReasonBoundCreated)
	}
}

func TestProjectDeletionWithoutIDOnlyRemovesTheFinalizer(t *testing.T) {
	ctx := context.Background()
	project := newTestProject()
	project.Spec.ProjectID = ""
	project.Finalizers = []string{FinalizerName}
	deletionTimestamp := metav1.NewTime(time.Now())
	project.DeletionTimestamp = &deletionTimestamp
	r := newTestReconciler(t, project)

	stop, result, err := r.reconcileFinalizers(ctx, project)
	if err != nil || !stop || result.RequeueAfter != 0 {
		t.Fatalf("reconcileFinalizers() = %t, %+v, %v; want deletion to complete", stop, result, err)
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(project), &operatorv1alpha1.Project{}); !apierrors.IsNotFound(err) {
		t.Fatalf("Get after the finalizer removal = %v, want NotFound", err)
	}
}

func newPlatformAPI(zones ...adminclient.AvailabilityZone) *apiclienttest.Fake {
	api := newTestAPI()
	api.AddProject(adminclient.Project{ID: testProjectID, OrganizationID: testOrgaID, Name: "project"})
	api.SetAvailabilityZones(zones...)
	return api
}

func decodePlatformValues(t *testing.T, spx string) (map[string]any, string) {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(spx)
	if err != nil {
		t.Fatalf("platform values are not base64: %v", err)
	}
	var values map[string]any
	if err := json.Unmarshal(data, &values); err != nil {
		t.Fatalf("platform values are not JSON: %v", err)
	}
	return values, string(data)
}

func TestPlatformValues(t *testing.T) {
	project := newTestProject()
	project.Status.ProjectID = testProjectID
	project.Spec.GitOps = &operatorv1alpha1.ProjectGitOpsSpec{
		ValuesLocation: &operatorv1alpha1.ProjectValuesLocationSpec{
			RepoURL:     "https://example.test/values.git",
			Credentials: &operatorv1alpha1.ProjectGitCredentialsSpec{Username: "private-user", Password: "private-password"},
		},
	}
	org := boundOrganization()
	org.Spec.Name = "Acme"
	platform := &adminclient.Platform{
		Namespace: "spx-ns", AppProject: "spx-app",
		AvailabilityZones: []adminclient.AvailabilityZone{{
			Name: "local", Destination: "in-cluster",
			Products: map[string]adminclient.Product{adminclient.ProductBackups: {Chart: &adminclient.Chart{RepoURL: "r", Chart: "sfs-baas", TargetRevision: "1"}}},
		}},
	}

	spx, err := platformValues(project, org, platform)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(spx, ",{}$") {
		t.Errorf("Argo CD would alter a parameter containing commas, braces or $: %q", spx)
	}
	values, raw := decodePlatformValues(t, spx)
	if strings.Contains(raw, "private") {
		t.Errorf("the platform values contain the values repository credentials: %s", raw)
	}
	want := map[string]any{
		"organization": map[string]any{"id": testOrgaID, "name": "Acme"},
		"project":      map[string]any{"id": testProjectID, "name": project.Name},
		"namespace":    "spx-ns",
		"appProject":   "spx-app",
	}
	for key, value := range want {
		if got, _ := json.Marshal(values[key]); string(got) != mustJSON(t, value) {
			t.Errorf("%s = %s, want %s", key, got, mustJSON(t, value))
		}
	}
	zones, _ := values["availabilityZones"].([]any)
	if len(zones) != 1 || zones[0].(map[string]any)["destination"] != "in-cluster" {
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

func TestPlatformKeepsTheZonesOfTheProject(t *testing.T) {
	project := newTestProject()
	project.Status.ProjectID = testProjectID
	project.Status.AvailableZones = []operatorv1alpha1.AvailableZoneStatus{
		{Name: "fr-a", ClusterName: "a", Destination: "in-cluster"},
		{Name: "fr-b", ClusterName: "b", Destination: "b"},
	}
	r := newTestReconciler(t)
	r.API = newPlatformAPI(
		adminclient.AvailabilityZone{Name: "local", Destination: "in-cluster"},
		adminclient.AvailabilityZone{Name: "other", Destination: "z"},
	)

	platform, err := r.platform(context.Background(), project, boundOrganization())
	if err != nil {
		t.Fatal(err)
	}
	if len(platform.AvailabilityZones) != 1 || platform.AvailabilityZones[0].Name != "local" {
		t.Errorf("zones = %+v, want only the zone of cluster a", platform.AvailabilityZones)
	}
	if missing := missingZones(project, platform); !slices.Equal(missing, []string{"fr-b"}) {
		t.Errorf("missing zones = %v, want [fr-b]", missing)
	}
}

func TestPlatformErrors(t *testing.T) {
	project := newTestProject()
	project.Status.ProjectID = testProjectID
	unconfigured := newPlatformAPI()
	unconfigured.SetConfigured(false)

	for name, tc := range map[string]struct {
		api  apiclient.Provider
		want func(error) bool
	}{
		"no API":         {nil, func(err error) bool { return errors.Is(err, apiclient.ErrNotConfigured) }},
		"not configured": {unconfigured, func(err error) bool { return errors.Is(err, apiclient.ErrNotConfigured) }},
		"unknown project": {newTestAPI(), func(err error) bool {
			return errors.Is(err, adminclient.ErrNotFound)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestReconciler(t)
			r.API = tc.api
			if _, err := r.platform(context.Background(), project, boundOrganization()); !tc.want(err) {
				t.Errorf("unexpected error %v", err)
			}
		})
	}
}

func TestResolveManifestLocation(t *testing.T) {
	defaults := GitOpsConfig{RepoURL: "ghcr.io/super-phenix/charts", Chart: "sfs-gitops", TargetRevision: "0.2.0"}
	for name, tc := range map[string]struct {
		override *operatorv1alpha1.ProjectManifestLocationSpec
		want     manifestLocation
	}{
		"default": {nil, manifestLocation(defaults)},
		"version": {&operatorv1alpha1.ProjectManifestLocationSpec{TargetRevision: "0.3.0"},
			manifestLocation{RepoURL: "ghcr.io/super-phenix/charts", Chart: "sfs-gitops", TargetRevision: "0.3.0"}},
		"git repository": {&operatorv1alpha1.ProjectManifestLocationSpec{RepoURL: "https://git.test/charts.git", Path: "sfs-gitops", TargetRevision: "main"},
			manifestLocation{RepoURL: "https://git.test/charts.git", Path: "sfs-gitops", TargetRevision: "main"}},
		"other chart repository": {&operatorv1alpha1.ProjectManifestLocationSpec{RepoURL: "registry.test/charts", Chart: "my-gitops"},
			manifestLocation{RepoURL: "registry.test/charts", Chart: "my-gitops", TargetRevision: "0.2.0"}},
	} {
		t.Run(name, func(t *testing.T) {
			project := newTestProject()
			if tc.override != nil {
				project.Spec.GitOps = &operatorv1alpha1.ProjectGitOpsSpec{ManifestLocation: tc.override}
			}
			r := &Reconciler{GitOpsConfig: defaults}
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
	project := newTestProject()
	project.Status.ProjectID = testProjectID
	platform := &adminclient.Platform{
		Namespace: "spx-" + testProjectID, AppProject: "spx-" + testProjectID,
		AvailabilityZones: []adminclient.AvailabilityZone{{
			Name: "local", Destination: "in-cluster",
			Products: map[string]adminclient.Product{
				adminclient.ProductKubernetes: {
					Chart:        &adminclient.Chart{RepoURL: "ghcr.io/super-phenix/charts", Chart: "sfs-kaas", TargetRevision: "0.12.0"},
					KubeVersions: map[string]adminclient.KubeVersion{"v1.35.5": {}},
				},
			},
		}},
	}
	spx, err := platformValues(project, boundOrganization(), platform)
	if err != nil {
		t.Fatal(err)
	}

	ch, err := loader.Load("../../../components/dependencies/sfs-gitops")
	if err != nil {
		t.Fatalf("load sfs-gitops chart: %v", err)
	}
	values := chartutil.CoalesceTables(map[string]any{"spx": spx}, map[string]any{
		"spx":        map[string]any{"appProject": "default"},
		"kubernetes": map[string]any{"k1": map[string]any{"location": "local", "kubeVersion": "v1.35.5"}},
	})
	renderValues, err := chartutil.ToRenderValues(ch, values, chartutil.ReleaseOptions{
		Name: "gitops", Namespace: platform.Namespace, Revision: 1, IsInstall: true,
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
	eid := spxId.ToSPXID(uuid.NewSHA1(uuid.MustParse(testProjectID), []byte("k1")).String())
	if app.Name != "kaas-"+eid || app.Spec.Project != platform.AppProject ||
		app.Spec.Destination.Name != "in-cluster" || app.Spec.Destination.Namespace != platform.Namespace {
		t.Errorf("unexpected Application %s: project %q, destination %+v", app.Name, app.Spec.Project, app.Spec.Destination)
	}
}
