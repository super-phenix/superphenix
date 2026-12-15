package organization

import (
	"strings"
	"time"

	"github.com/google/uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/apiclient/apiclienttest"
	adminclient "github.com/super-phenix/superphenix/pkg/superphenix-admin-client"
)

const (
	testOrganizationID = "9f1c2d3e-4b5a-4c6d-8e7f-0a1b2c3d4e5f"
	testProjectID      = "6ba7b810-9dad-41d1-80b4-00c04fd430c8"
	testOwnerID        = "1b4e28ba-2fa1-41d2-883f-0016d3cca427"
	resync             = 10 * time.Minute
)

var _ = Describe("Organization Controller", func() {
	var (
		namespace string
		api       *apiclienttest.Fake
		r         *Reconciler
	)

	newNamespace := func() string {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "org-test-"}}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, ns) })
		return ns.Name
	}

	createOrganization := func(name, displayName string) *operatorv1alpha1.Organization {
		org := &operatorv1alpha1.Organization{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec: operatorv1alpha1.OrganizationSpec{
				OrganizationID: testOrganizationID,
				Name:           displayName,
			},
		}
		Expect(k8sClient.Create(ctx, org)).To(Succeed())
		return org
	}

	createProject := func(projectNamespace, name string, ref operatorv1alpha1.OrganizationReference) *operatorv1alpha1.Project {
		proj := &operatorv1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: projectNamespace},
			Spec: operatorv1alpha1.ProjectSpec{
				ProjectID:       testProjectID,
				OrganizationRef: ref,
			},
		}
		Expect(k8sClient.Create(ctx, proj)).To(Succeed())
		return proj
	}

	reconcileOrg := func(org *operatorv1alpha1.Organization) (ctrl.Result, error) {
		return r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(org)})
	}

	fetch := func(org *operatorv1alpha1.Organization) *operatorv1alpha1.Organization {
		stored := &operatorv1alpha1.Organization{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(org), stored)).To(Succeed())
		return stored
	}

	boundCondition := func(org *operatorv1alpha1.Organization) *metav1.Condition {
		return meta.FindStatusCondition(fetch(org).Status.Conditions, operatorv1alpha1.ConditionTypeBound)
	}

	BeforeEach(func() {
		namespace = newNamespace()
		api = &apiclienttest.Fake{}
		api.AddOrganization(adminclient.Organization{ID: testOrganizationID, Name: "existing", OwnerID: testOwnerID})
		r = &Reconciler{
			Client:            k8sClient,
			Scheme:            k8sClient.Scheme(),
			OperatorNamespace: namespace,
			API:               api,
		}
	})

	Context("when reconciling a new Organization", func() {
		It("should add the finalizer", func() {
			org := createOrganization("finalizer", "")

			_, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(controllerutil.ContainsFinalizer(fetch(org), FinalizerName)).To(BeTrue())
		})

		It("should ignore Organizations that no longer exist", func() {
			res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "missing", Namespace: namespace}})
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(Equal(ctrl.Result{}))
		})
	})

	expectBound := func(org *operatorv1alpha1.Organization, status metav1.ConditionStatus, reason string) *metav1.Condition {
		cond := boundCondition(org)
		Expect(cond).NotTo(BeNil())
		Expect(cond.Status).To(Equal(status))
		Expect(cond.Reason).To(Equal(reason))
		return cond
	}

	expectRequeue := func(org *operatorv1alpha1.Organization, after time.Duration) {
		res, err := reconcileOrg(org)
		Expect(err).NotTo(HaveOccurred())
		Expect(res.RequeueAfter).To(Equal(after))
	}

	Context("when binding to the Superphenix API", func() {
		It("should bind to an existing organization", func() {
			org := createOrganization("bound", "")

			expectRequeue(org, resync)
			cond := expectBound(org, metav1.ConditionTrue, operatorv1alpha1.ReasonBoundFound)
			Expect(cond.Message).To(Equal("Organization is bound to Superphenix"))
		})

		It("should not create a missing organization", func() {
			api.DeleteOrganization(testOrganizationID)
			org := createOrganization("missing", "")

			expectRequeue(org, 30*time.Second)
			cond := expectBound(org, metav1.ConditionFalse, operatorv1alpha1.ReasonBoundNotFound)
			Expect(cond.Message).To(Equal("Organization " + testOrganizationID + " does not exist in Superphenix"))
		})

		It("should report an organization deleted through the API", func() {
			org := createOrganization("deleted", "")
			expectRequeue(org, resync)

			api.DeleteOrganization(testOrganizationID)
			expectRequeue(org, 30*time.Second)
			expectBound(org, metav1.ConditionFalse, operatorv1alpha1.ReasonBoundNotFound)
		})

		It("should report an API that is not configured", func() {
			api.SetConfigured(false)
			org := createOrganization("unconfigured", "")

			expectRequeue(org, 30*time.Second)
			expectBound(org, metav1.ConditionFalse, operatorv1alpha1.ReasonAPIUnavailable)
		})

		It("should report an organization when the API is nil", func() {
			r.API = nil
			org := createOrganization("nil-api", "")

			expectRequeue(org, 30*time.Second)
			expectBound(org, metav1.ConditionFalse, operatorv1alpha1.ReasonAPIUnavailable)
		})

		It("should report API errors", func() {
			api.SetError(&adminclient.Error{StatusCode: 500, Body: "boom"})
			org := createOrganization("api-error", "")

			expectRequeue(org, 30*time.Second)
			cond := expectBound(org, metav1.ConditionFalse, operatorv1alpha1.ReasonAPIError)
			Expect(cond.Message).To(ContainSubstring("boom"))
		})
	})

	Context("when validating Organizations", func() {
		It("should require an organizationID", func() {
			org := &operatorv1alpha1.Organization{
				ObjectMeta: metav1.ObjectMeta{Name: "no-id", Namespace: namespace},
				Spec:       operatorv1alpha1.OrganizationSpec{Name: "Acme"},
			}
			Expect(k8sClient.Create(ctx, org)).NotTo(Succeed())
		})

		It("should reject changing the organizationID", func() {
			org := createOrganization("change-id", "Acme")
			stored := fetch(org)
			stored.Spec.OrganizationID = uuid.NewString()
			Expect(k8sClient.Update(ctx, stored)).To(MatchError(ContainSubstring("organizationID is immutable")))
		})

		It("should reject names that are not RFC 1123 labels", func() {
			org := &operatorv1alpha1.Organization{
				ObjectMeta: metav1.ObjectMeta{Name: strings.Repeat("a", 64), Namespace: namespace},
				Spec:       operatorv1alpha1.OrganizationSpec{OrganizationID: testOrganizationID},
			}
			Expect(k8sClient.Create(ctx, org)).To(MatchError(ContainSubstring("RFC 1123 label")))
			org.Name = "with.dot"
			Expect(k8sClient.Create(ctx, org)).To(MatchError(ContainSubstring("RFC 1123 label")))
		})
	})

	Context("when updating the status", func() {
		It("should use metadata.name as the display name by default", func() {
			org := createOrganization("metadata-name", "")

			_, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(fetch(org).Status.DisplayName).To(Equal("metadata-name"))
		})

		It("should prefer spec.name as the display name", func() {
			org := createOrganization("spec-name", "Acme")

			_, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(fetch(org).Status.DisplayName).To(Equal("Acme"))
		})

		It("should record the observed generation", func() {
			org := createOrganization("generation", "")
			_, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())

			By("Changing the spec to bump the generation")
			stored := fetch(org)
			stored.Spec.Name = "renamed"
			Expect(k8sClient.Update(ctx, stored)).To(Succeed())
			Expect(stored.Generation).To(BeNumerically(">", 1))

			_, err = reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			updated := fetch(org)
			Expect(updated.Status.ObservedGeneration).To(Equal(stored.Generation))
			Expect(updated.Status.DisplayName).To(Equal("renamed"))
			Expect(meta.FindStatusCondition(updated.Status.Conditions, operatorv1alpha1.ConditionTypeBound).ObservedGeneration).To(Equal(stored.Generation))
		})
	})

	Context("when deleting an Organization", func() {
		// deleteOrganization adds the finalizer through a reconcile, then requests the deletion.
		deleteOrganization := func(org *operatorv1alpha1.Organization) {
			_, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(k8sClient.Delete(ctx, org)).To(Succeed())
		}

		expectDeletionBlocked := func(org *operatorv1alpha1.Organization) {
			res, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(res.RequeueAfter).To(Equal(time.Minute))
			Expect(controllerutil.ContainsFinalizer(fetch(org), FinalizerName)).To(BeTrue())
		}

		expectDeleted := func(org *operatorv1alpha1.Organization) {
			res, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(Equal(ctrl.Result{}))
			err = k8sClient.Get(ctx, client.ObjectKeyFromObject(org), &operatorv1alpha1.Organization{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the Organization should be gone once its finalizer is removed")
		}

		It("should block deletion while a Project in the same namespace references it", func() {
			org := createOrganization("referenced-same-ns", "")
			proj := createProject(namespace, "proj", operatorv1alpha1.OrganizationReference{Name: org.Name})
			deleteOrganization(org)

			expectDeletionBlocked(org)

			By("Deleting the referencing Project")
			Expect(k8sClient.Delete(ctx, proj)).To(Succeed())
			expectDeleted(org)
		})

		It("should block deletion while a Project references it with an explicit namespace", func() {
			org := createOrganization("referenced-explicit-ns", "")
			otherNamespace := newNamespace()
			proj := createProject(otherNamespace, "proj", operatorv1alpha1.OrganizationReference{Name: org.Name, Namespace: namespace})
			deleteOrganization(org)

			expectDeletionBlocked(org)

			By("Deleting the referencing Project")
			Expect(k8sClient.Delete(ctx, proj)).To(Succeed())
			expectDeleted(org)
		})

		It("should proceed when no Project references it", func() {
			org := createOrganization("unreferenced", "")
			otherNamespace := newNamespace()
			// Same name but resolved in another namespace, and a different Organization in the same namespace.
			createProject(otherNamespace, "other-ns", operatorv1alpha1.OrganizationReference{Name: org.Name})
			createProject(namespace, "other-org", operatorv1alpha1.OrganizationReference{Name: "another-org"})
			deleteOrganization(org)

			expectDeleted(org)
		})
	})

	Context("when filtering by namespace", func() {
		It("should ignore Organizations outside the operator namespace", func() {
			org := createOrganization("other-namespace", "")
			r.OperatorNamespace = "some-other-namespace"

			res, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(Equal(ctrl.Result{}))

			stored := fetch(org)
			Expect(stored.Finalizers).To(BeEmpty())
			Expect(stored.Status.Conditions).To(BeEmpty())
		})

		It("should reconcile every namespace when no operator namespace is set", func() {
			org := createOrganization("all-namespaces", "")
			r.OperatorNamespace = ""

			_, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(controllerutil.ContainsFinalizer(fetch(org), FinalizerName)).To(BeTrue())
		})
	})

	Context("when mapping Projects to Organizations", func() {
		It("should default the Organization namespace to the Project namespace", func() {
			proj := &operatorv1alpha1.Project{
				ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "project-ns"},
				Spec:       operatorv1alpha1.ProjectSpec{OrganizationRef: operatorv1alpha1.OrganizationReference{Name: "org"}},
			}
			Expect(r.findOrganizationsForProject(ctx, proj)).To(Equal([]ctrl.Request{
				{NamespacedName: types.NamespacedName{Name: "org", Namespace: "project-ns"}},
			}))
		})

		It("should use the explicit Organization namespace", func() {
			proj := &operatorv1alpha1.Project{
				ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "project-ns"},
				Spec:       operatorv1alpha1.ProjectSpec{OrganizationRef: operatorv1alpha1.OrganizationReference{Name: "org", Namespace: "org-ns"}},
			}
			Expect(r.findOrganizationsForProject(ctx, proj)).To(Equal([]ctrl.Request{
				{NamespacedName: types.NamespacedName{Name: "org", Namespace: "org-ns"}},
			}))
		})

		It("should ignore objects that are not Projects", func() {
			Expect(r.findOrganizationsForProject(ctx, &operatorv1alpha1.Organization{})).To(BeNil())
		})
	})
})
