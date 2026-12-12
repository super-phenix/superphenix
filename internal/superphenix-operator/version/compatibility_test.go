package version

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestIsDowngrade(t *testing.T) {
	tests := []struct {
		current, target string
		want            bool
		wantErr         bool
	}{
		{"1.2.0", "1.1.0", true, false},
		{"v1.2.0", "1.1.9", true, false},
		{"1.2.0", "1.2.0-rc.1", true, false},
		{"1.1.0", "1.2.0", false, false},
		{"1.2.0", "1.2.0", false, false},
		{"1.2.0", "v1.2.0", false, false},
		{"", "1.0.0", false, false},
		{"1.0.0", "", false, false},
		{"0.0.0", "1.0.0", false, false},
		{"1.0.0", "0.0.0", false, false},
		{"not-a-version", "1.0.0", false, true},
	}
	for _, tt := range tests {
		got, err := IsDowngrade(tt.current, tt.target)
		if tt.wantErr {
			assert.Error(t, err, "%s -> %s", tt.current, tt.target)
			continue
		}
		assert.NoError(t, err, "%s -> %s", tt.current, tt.target)
		assert.Equal(t, tt.want, got, "%s -> %s", tt.current, tt.target)
	}
}

func TestIsManagementUpgradeSupported(t *testing.T) {
	oldMin := MinOperatorVersion
	MinOperatorVersion = "1.0.0"
	defer func() { MinOperatorVersion = oldMin }()

	tests := []struct {
		name    string
		current string
		target  string
		wantErr bool
	}{
		{"First install", "", "1.1.0", false},
		{"Latest target", "1.0.0", "0.0.0", false},
		{"Supported upgrade", "1.0.0", "1.1.0", false},
		{"Unsupported upgrade below min", "0.9.0", "1.1.0", true},
		{"Unsupported upgrade to baseline", "0.9.0", "1.0.0", true},
		{"Supported from baseline", "1.0.0", "1.0.0", false},
		{"Supported upgrade to newer", "1.0.0", "2.0.0", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := IsOperatorUpgradeSupported(tt.current, tt.target)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestIsClusterUpgradeSupported(t *testing.T) {
	oldMin := MinClusterVersion
	oldMax := MaxClusterVersion
	MinClusterVersion = "1.0.0"
	MaxClusterVersion = "2.0.0"
	defer func() {
		MinClusterVersion = oldMin
		MaxClusterVersion = oldMax
	}()

	tests := []struct {
		name    string
		current string
		target  string
		wantErr bool
	}{
		{"Same version", "1.1.0", "1.1.0", false},
		{"Latest target", "1.1.0", "0.0.0", false},
		{"Supported upgrade", "1.0.0", "1.1.0", false},
		{"Unsupported upgrade to max", "1.1.0", "2.0.0", true},
		{"Unsupported upgrade below min", "0.9.0", "1.1.0", true},
		{"Unsupported upgrade to baseline", "0.9.0", "1.0.0", true},
		{"Unsupported upgrade above max", "1.5.0", "2.1.0", true},
		{"Unsupported upgrade from above max", "2.1.0", "2.2.0", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := IsClusterUpgradeSupported(tt.current, tt.target)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestIsClusterCompatibleWithManagement(t *testing.T) {
	oldMin := MinClusterVersion
	oldMax := MaxClusterVersion
	MinClusterVersion = "1.0.0"
	MaxClusterVersion = "2.0.0"
	defer func() {
		MinClusterVersion = oldMin
		MaxClusterVersion = oldMax
	}()

	tests := []struct {
		name              string
		clusterVersion    string
		managementVersion string
		wantErr           bool
	}{
		{"Supported version", "1.0.0", "1.0.0", false},
		{"Supported version newer cluster", "1.1.0", "1.0.0", false},
		{"Supported version newer mgmt", "1.0.0", "1.1.0", false},
		{"Incompatible version (at max)", "2.0.0", "1.0.0", true},
		{"Incompatible version (below min)", "0.9.0", "1.0.0", true},
		{"Incompatible version (above max)", "2.1.0", "1.0.0", true},
		{"Latest cluster compatible", "0.0.0", "1.0.0", false},
		{"Empty management", "1.0.0", "", false},
		{"Latest management", "1.1.0", "0.0.0", false},
		{"Unknown management version (still works)", "1.0.0", "9.9.9", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := IsClusterCompatibleWithOperator(tt.clusterVersion, tt.managementVersion)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestGetCurrentManagementVersion(t *testing.T) {
	scheme := runtime.NewScheme()

	t.Run("Application exists", func(t *testing.T) {
		app := &unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "argoproj.io/v1alpha1",
				"kind":       "Application",
				"metadata": map[string]any{
					"name":      ManagementAppName,
					"namespace": "spx-system",
				},
				"spec": map[string]any{
					"source": map[string]any{
						"targetRevision": "1.1.0",
					},
				},
			},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(app).Build()
		version, err := GetCurrentManagementVersion(t.Context(), c, "spx-system")
		assert.NoError(t, err)
		assert.Equal(t, "1.1.0", version)
	})

	t.Run("Application does not exist", func(t *testing.T) {
		c := fake.NewClientBuilder().WithScheme(scheme).Build()
		version, err := GetCurrentManagementVersion(t.Context(), c, "spx-system")
		assert.NoError(t, err)
		assert.Equal(t, "", version)
	})
}

func TestGetCurrentClusterVersion(t *testing.T) {
	scheme := runtime.NewScheme()

	t.Run("Cluster application exists", func(t *testing.T) {
		app := &unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "argoproj.io/v1alpha1",
				"kind":       "Application",
				"metadata": map[string]any{
					"name":      "cluster1",
					"namespace": "spx-system",
				},
				"spec": map[string]any{
					"source": map[string]any{
						"targetRevision": "1.2.0",
					},
				},
			},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(app).Build()
		version, err := GetCurrentClusterVersion(t.Context(), c, "cluster1", "spx-system")
		assert.NoError(t, err)
		assert.Equal(t, "1.2.0", version)
	})

	t.Run("Cluster application does not exist", func(t *testing.T) {
		c := fake.NewClientBuilder().WithScheme(scheme).Build()
		version, err := GetCurrentClusterVersion(t.Context(), c, "cluster1", "spx-system")
		assert.NoError(t, err)
		assert.Equal(t, "", version)
	})
}
