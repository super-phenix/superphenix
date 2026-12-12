package organization

import (
	"errors"
	"time"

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
	"github.com/super-phenix/superphenix/internal/superphenix-operator/db/dbtest"
)

const (
	testOrganizationID = "9f1c2d3e-4b5a-4c6d-8e7f-0a1b2c3d4e5f"
	testProjectID      = "6ba7b810-9dad-41d1-80b4-00c04fd430c8"
)

var _ = Describe("Organization Controller", func() {
	var (
		namespace string
		store     *dbtest.Fake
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
		store = dbtest.NewConnected()
		store.AddOrganization(testOrganizationID)
		r = &Reconciler{
			Client:            k8sClient,
			Scheme:            k8sClient.Scheme(),
			OperatorNamespace: namespace,
			DB:                store,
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

	Context("when binding to the database", func() {
		It("should set Bound=True when the Organization exists in the database", func() {
			org := createOrganization("bound", "")

			res, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(Equal(ctrl.Result{}))

			cond := boundCondition(org)
			Expect(cond).NotTo(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal(operatorv1alpha1.ReasonBoundFound))
		})

		It("should set Bound=False when the Organization is not in the database", func() {
			r.DB = dbtest.NewConnected()
			org := createOrganization("unbound", "")

			res, err := reconcileOrg(org)
			Expect(err).NotTo(HaveOccurred())
			Expect(res).To(Equal(ctrl.Result{}))

			cond := boundCondition(org)
			Expect(cond).NotTo(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionFalse))
			Expect(cond.Reason).To(Equal(operatorv1alpha1.ReasonBoundFailed))
			Expect(cond.Message).To(Equal("Organization not found in Superphenix Database"))
		})

		DescribeTable("should requeue while the database is not connected",
			func(disconnect func()) {
				disconnect()
				org := createOrganization("disconnected", "")

				res, err := reconcileOrg(org)
				Expect(err).NotTo(HaveOccurred())
				Expect(res.RequeueAfter).To(Equal(30 * time.Second))

				cond := boundCondition(org)
				Expect(cond).NotTo(BeNil())
				Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				Expect(cond.Message).To(ContainSubstring("connection not initialized"))
			},
			Entry("store not connected", func() { store.SetConnected(false) }),
			Entry("nil store", func() { r.DB = nil }),
		)

		It("should return the database error and leave the status untouched", func() {
			storeErr := errors.New("db down")
			store.SetError(storeErr)
			org := createOrganization("db-error", "")

			_, err := reconcileOrg(org)
			Expect(err).To(MatchError(storeErr))
			Expect(boundCondition(org)).To(BeNil())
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
