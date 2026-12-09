package kaas

import (
	"context"
	"strings"
	"testing"

	"gopkg.in/yaml.v2"
)

// TestCreateKaaSAppValues_NetworkMultiqueue checks the worker multiqueue flag is
// rendered only when enabled, bumps the group version when it changes (the worker
// template must be recreated for KubeVirt to apply it), and is read back from the
// values so an unchanged update keeps the version.
func TestCreateKaaSAppValues_NetworkMultiqueue(t *testing.T) {
	kaasConfig := KaaSConfig{
		StorageClasses: []ClassMapping{{Shortname: "sc1", Fullname: "storage-class-1"}},
	}
	groupWith := func(enabled bool, version int) Group {
		g := nodeRoleGroup("", version)
		g.NetworkInterfaceMultiqueue = enabled
		return g
	}

	tests := []struct {
		name        string
		enabled     bool
		old         *bool // nil: create, otherwise update from a group with this value
		wantVersion int
	}{
		{name: "disabled by default", wantVersion: 1},
		{name: "enabled", enabled: true, wantVersion: 1},
		{name: "unchanged keeps the version", enabled: true, old: boolPtr(true), wantVersion: 1},
		{name: "enabling bumps the version", enabled: true, old: boolPtr(false), wantVersion: 2},
		{name: "disabling bumps the version", enabled: false, old: boolPtr(true), wantVersion: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var oldSpec *KaaSSpec
			if tt.old != nil {
				old := nodeRoleSpec(groupWith(*tt.old, 1))
				oldSpec = &old
			}

			values, _, err := CreateKaaSAppValues(context.Background(), "test-cluster", "test-loc",
				nodeRoleSpec(groupWith(tt.enabled, 0)), kaasConfig, oldSpec)
			if err != nil {
				t.Fatalf("CreateKaaSAppValues() error = %v", err)
			}

			var parsed Values
			if err := yaml.Unmarshal([]byte(values), &parsed); err != nil {
				t.Fatalf("invalid values YAML: %v", err)
			}
			template := parsed.Clusters["test-cluster"].Workers.Instances[nodeRoleGroup("", 0).Name].Template
			if template.NetworkInterfaceMultiqueue != tt.enabled {
				t.Errorf("template.networkInterfaceMultiqueue = %v, want %v", template.NetworkInterfaceMultiqueue, tt.enabled)
			}
			if !tt.enabled && strings.Contains(values, "networkInterfaceMultiqueue") {
				t.Errorf("values should not contain networkInterfaceMultiqueue:\n%s", values)
			}
			if template.Version != tt.wantVersion {
				t.Errorf("template.version = %d, want %d", template.Version, tt.wantVersion)
			}

			// The console and the next update read the spec back from the values.
			got, err := ConvertAppToUpdateKaaSSpec(appViewWithHelmValues(values))
			if err != nil {
				t.Fatalf("ConvertAppToUpdateKaaSSpec() error = %v", err)
			}
			if got.Groups[0].NetworkInterfaceMultiqueue != tt.enabled {
				t.Errorf("converted group networkInterfaceMultiqueue = %v, want %v", got.Groups[0].NetworkInterfaceMultiqueue, tt.enabled)
			}
		})
	}
}
