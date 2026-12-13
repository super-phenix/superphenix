package webhooks

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
)

func clusterWithVersion(v string) *operatorv1alpha1.Cluster {
	return &operatorv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "c1", Namespace: "default"},
		Spec:       operatorv1alpha1.ClusterSpec{Version: v},
	}
}

func TestClusterValidatorUpdate(t *testing.T) {
	tests := []struct {
		name       string
		old, new   string
		disable    bool
		wantReject bool
		wantMsg    string
	}{
		{name: "downgrade rejected", old: "1.2.0", new: "1.1.0", wantReject: true, wantMsg: "downgrading from 1.2.0 to 1.1.0"},
		{name: "downgrade to prerelease rejected", old: "1.2.0", new: "1.2.0-rc.1", wantReject: true},
		{name: "upgrade allowed", old: "1.1.0", new: "1.2.0"},
		{name: "same version allowed", old: "1.2.0", new: "1.2.0"},
		{name: "v prefix equivalence allowed", old: "1.2.0", new: "v1.2.0"},
		{name: "setting a version allowed", old: "", new: "1.0.0"},
		{name: "clearing rejected", old: "1.2.0", new: "", wantReject: true, wantMsg: "cannot be cleared"},
		{name: "dev version allowed", old: "1.2.0", new: "0.0.0"},
		{name: "invalid new version rejected", old: "1.2.0", new: "not-a-version", wantReject: true, wantMsg: "invalid version"},
		{name: "invalid stored version replaceable", old: "not-a-version", new: "1.0.0"},
		{name: "invalid stored version not replaceable by invalid", old: "bad", new: "worse", wantReject: true, wantMsg: "invalid version"},
		{name: "disable flag skips downgrade", old: "1.2.0", new: "1.1.0", disable: true},
		{name: "disable flag skips clearing", old: "1.2.0", new: "", disable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &ClusterValidator{DisableVersionValidation: tt.disable}
			warnings, err := v.ValidateUpdate(t.Context(), clusterWithVersion(tt.old), clusterWithVersion(tt.new))
			assert.Empty(t, warnings)
			if !tt.wantReject {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.True(t, apierrors.IsInvalid(err), "expected Invalid error, got %v", err)
			assert.Contains(t, err.Error(), "spec.version")
			assert.Contains(t, err.Error(), tt.wantMsg)
		})
	}
}

func TestClusterValidatorCreateAndDelete(t *testing.T) {
	v := &ClusterValidator{}
	_, err := v.ValidateCreate(t.Context(), clusterWithVersion("1.0.0"))
	assert.NoError(t, err)
	_, err = v.ValidateDelete(t.Context(), clusterWithVersion("1.0.0"))
	assert.NoError(t, err)
}

func newFakeReader(t *testing.T, objs ...client.Object) client.Reader {
	t.Helper()
	s := runtime.NewScheme()
	require.NoError(t, operatorv1alpha1.AddToScheme(s))
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
}

func testCluster(name, namespace string) *operatorv1alpha1.Cluster {
	return &operatorv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
}

func testOrganization(name, namespace string) *operatorv1alpha1.Organization {
	return &operatorv1alpha1.Organization{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
}

func testProject(azs ...operatorv1alpha1.AvailabilityZoneReference) *operatorv1alpha1.Project {
	return &operatorv1alpha1.Project{
		ObjectMeta: metav1.ObjectMeta{Name: "p1", Namespace: "tenants"},
		Spec: operatorv1alpha1.ProjectSpec{
			ProjectID:         "6ba7b810-9dad-41d1-80b4-00c04fd430c8",
			OrganizationRef:   operatorv1alpha1.OrganizationReference{Name: "org"},
			AvailabilityZones: azs,
		},
	}
}

func TestProjectValidatorAvailabilityZones(t *testing.T) {
	reader := newFakeReader(t,
		testOrganization("org", "tenants"),
		testCluster("az1", "tenants"),
		testCluster("az2", "infra"),
	)
	v := &ProjectValidator{Reader: reader}

	t.Run("existing AZ in project namespace accepted", func(t *testing.T) {
		warnings, err := v.ValidateCreate(t.Context(), testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "az1"}))
		assert.NoError(t, err)
		assert.Empty(t, warnings)
	})

	t.Run("existing AZ in explicit namespace accepted", func(t *testing.T) {
		_, err := v.ValidateCreate(t.Context(), testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "az2", Namespace: "infra"}))
		assert.NoError(t, err)
	})

	t.Run("namespace defaults to the project namespace", func(t *testing.T) {
		// az2 exists in "infra" only, so the defaulted lookup in "tenants" must fail.
		_, err := v.ValidateCreate(t.Context(), testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "az2"}))
		require.Error(t, err)
		assert.True(t, apierrors.IsInvalid(err))
		assert.Contains(t, err.Error(), "tenants/az2")
	})

	t.Run("missing AZ rejected with its name", func(t *testing.T) {
		_, err := v.ValidateCreate(t.Context(), testProject(
			operatorv1alpha1.AvailabilityZoneReference{Name: "az1"},
			operatorv1alpha1.AvailabilityZoneReference{Name: "ghost"},
		))
		require.Error(t, err)
		assert.True(t, apierrors.IsInvalid(err))
		assert.Contains(t, err.Error(), "spec.availabilityZones[1]")
		assert.Contains(t, err.Error(), "tenants/ghost")
		assert.NotContains(t, err.Error(), "az1")
	})

	t.Run("update adding a missing AZ rejected", func(t *testing.T) {
		old := testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "az1"})
		updated := testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "az1"}, operatorv1alpha1.AvailabilityZoneReference{Name: "ghost"})
		_, err := v.ValidateUpdate(t.Context(), old, updated)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ghost")
	})

	t.Run("update keeping an already referenced missing AZ accepted", func(t *testing.T) {
		old := testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "deleted"})
		updated := testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "deleted"})
		updated.Labels = map[string]string{"foo": "bar"}
		_, err := v.ValidateUpdate(t.Context(), old, updated)
		assert.NoError(t, err)
	})

	t.Run("update of a project being deleted accepted", func(t *testing.T) {
		old := testProject()
		updated := testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "ghost"})
		now := metav1.Now()
		updated.DeletionTimestamp = &now
		_, err := v.ValidateUpdate(t.Context(), old, updated)
		assert.NoError(t, err)
	})
}

func TestProjectValidatorOrganizationWarning(t *testing.T) {
	v := &ProjectValidator{Reader: newFakeReader(t, testCluster("az1", "tenants"))}

	warnings, err := v.ValidateCreate(t.Context(), testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "az1"}))
	assert.NoError(t, err, "a missing Organization must not reject the Project")
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "tenants/org")

	// Unchanged organizationRef on update: no lookup, no warning.
	p := testProject(operatorv1alpha1.AvailabilityZoneReference{Name: "az1"})
	warnings, err = v.ValidateUpdate(t.Context(), p, p.DeepCopy())
	assert.NoError(t, err)
	assert.Empty(t, warnings)
}
