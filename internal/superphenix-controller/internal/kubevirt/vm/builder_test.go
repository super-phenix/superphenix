package vm

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/informers"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/pkg/config"
	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	k8smetav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/cache"
	v1 "kubevirt.io/api/core/v1"
)

func setFakeSubnetWatcher(t *testing.T, subnets ...*unstructured.Unstructured) {
	t.Helper()
	idx := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	for _, s := range subnets {
		if err := idx.Add(s); err != nil {
			t.Fatalf("failed to add subnet to indexer: %v", err)
		}
	}
	old, had := informers.WatcherSet[informers.Subnet]
	informers.WatcherSet[informers.Subnet] = informers.Watcher{Indexer: idx}
	t.Cleanup(func() {
		if had {
			informers.WatcherSet[informers.Subnet] = old
		} else {
			delete(informers.WatcherSet, informers.Subnet)
		}
	})
}

func newSubnetUnstructured(name, namespace, cidr string) *unstructured.Unstructured {
	return &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "kubeovn.io/v1",
			"kind":       "Subnet",
			"metadata": map[string]interface{}{
				"name":      name,
				"namespace": namespace,
				"labels": map[string]interface{}{
					spxId.SpxLabelProjectID: namespace,
				},
			},
			"spec": map[string]interface{}{
				"cidrBlock": cidr,
			},
		},
	}
}

func TestWithNetworks_InterfaceState(t *testing.T) {
	const namespace = "prj-test"
	subnetObj := newSubnetUnstructured("sub-1", namespace, "10.0.0.0/24")
	setFakeSubnetWatcher(t, subnetObj)

	tests := []struct {
		name      string
		enabled   *bool
		wantState v1.InterfaceState
	}{
		{
			name:      "nil enabled defaults to link up",
			enabled:   nil,
			wantState: v1.InterfaceStateLinkUp,
		},
		{
			name:      "explicit true enabled sets link up",
			enabled:   boolPtr(true),
			wantState: v1.InterfaceStateLinkUp,
		},
		{
			name:      "explicit false enabled sets link down",
			enabled:   boolPtr(false),
			wantState: v1.InterfaceStateLinkDown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm := &v1.VirtualMachine{
				Spec: v1.VirtualMachineSpec{
					Template: &v1.VirtualMachineInstanceTemplateSpec{
						ObjectMeta: k8smetav1.ObjectMeta{
							Annotations: make(map[string]string),
						},
					},
				},
			}

			networks := []Network{
				{
					Order:     0,
					SubnetEId: "sub-1",
					Model:     "virtio",
					Enabled:   tt.enabled,
				},
			}

			err := withNetworks(context.Background(), namespace, networks, vm)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(vm.Spec.Template.Spec.Domain.Devices.Interfaces) != 1 {
				t.Fatalf("expected 1 interface, got %d", len(vm.Spec.Template.Spec.Domain.Devices.Interfaces))
			}

			gotState := vm.Spec.Template.Spec.Domain.Devices.Interfaces[0].State
			if gotState != tt.wantState {
				t.Errorf("expected interface state %q, got %q", tt.wantState, gotState)
			}
		})
	}
}

func TestWithNetworks_SpecPreservedWhenDisabled(t *testing.T) {
	const namespace = "prj-test"
	subnet1 := newSubnetUnstructured("sub-1", namespace, "10.0.0.0/24")
	subnet2 := newSubnetUnstructured("sub-2", namespace, "10.0.1.0/24")
	setFakeSubnetWatcher(t, subnet1, subnet2)

	tests := []struct {
		name        string
		networks    []Network
		wantStates  map[string]v1.InterfaceState
		wantDefault string
	}{
		{
			name: "primary disabled and secondary enabled",
			networks: []Network{
				{
					Order:     0,
					SubnetEId: "sub-1",
					Model:     "virtio",
					Enabled:   boolPtr(false),
					IPv4:      "10.0.0.10",
				},
				{
					Order:     1,
					SubnetEId: "sub-2",
					Model:     "e1000",
					Enabled:   boolPtr(true),
					IPv4:      "10.0.1.20",
				},
			},
			wantStates: map[string]v1.InterfaceState{
				"interface-0": v1.InterfaceStateLinkDown,
				"interface-1": v1.InterfaceStateLinkUp,
			},
			wantDefault: "interface-0",
		},
		{
			name: "primary enabled and secondary disabled",
			networks: []Network{
				{
					Order:     0,
					SubnetEId: "sub-1",
					Model:     "virtio",
					Enabled:   boolPtr(true),
				},
				{
					Order:     1,
					SubnetEId: "sub-2",
					Model:     "virtio",
					Enabled:   boolPtr(false),
				},
			},
			wantStates: map[string]v1.InterfaceState{
				"interface-0": v1.InterfaceStateLinkUp,
				"interface-1": v1.InterfaceStateLinkDown,
			},
			wantDefault: "interface-0",
		},
		{
			name: "primary omitted (nil) and secondary disabled",
			networks: []Network{
				{
					Order:     0,
					SubnetEId: "sub-1",
					Model:     "virtio",
					Enabled:   nil,
				},
				{
					Order:     1,
					SubnetEId: "sub-2",
					Model:     "virtio",
					Enabled:   boolPtr(false),
				},
			},
			wantStates: map[string]v1.InterfaceState{
				"interface-0": v1.InterfaceStateLinkUp,
				"interface-1": v1.InterfaceStateLinkDown,
			},
			wantDefault: "interface-0",
		},
		{
			name: "all interfaces disabled",
			networks: []Network{
				{
					Order:     0,
					SubnetEId: "sub-1",
					Model:     "virtio",
					Enabled:   boolPtr(false),
				},
				{
					Order:     1,
					SubnetEId: "sub-2",
					Model:     "virtio",
					Enabled:   boolPtr(false),
				},
			},
			wantStates: map[string]v1.InterfaceState{
				"interface-0": v1.InterfaceStateLinkDown,
				"interface-1": v1.InterfaceStateLinkDown,
			},
			wantDefault: "interface-0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm := &v1.VirtualMachine{
				Spec: v1.VirtualMachineSpec{
					Template: &v1.VirtualMachineInstanceTemplateSpec{
						ObjectMeta: k8smetav1.ObjectMeta{
							Annotations: make(map[string]string),
						},
					},
				},
			}

			err := withNetworks(context.Background(), namespace, tt.networks, vm)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			// Verify interface count matches networks count
			if len(vm.Spec.Template.Spec.Domain.Devices.Interfaces) != len(tt.networks) {
				t.Errorf("expected %d interfaces, got %d", len(tt.networks), len(vm.Spec.Template.Spec.Domain.Devices.Interfaces))
			}

			// Verify network count matches networks count
			if len(vm.Spec.Template.Spec.Networks) != len(tt.networks) {
				t.Errorf("expected %d networks, got %d", len(tt.networks), len(vm.Spec.Template.Spec.Networks))
			}

			// Verify interface states
			for _, iface := range vm.Spec.Template.Spec.Domain.Devices.Interfaces {
				expectedState, ok := tt.wantStates[iface.Name]
				if !ok {
					t.Errorf("unexpected interface name %s", iface.Name)
					continue
				}
				if iface.State != expectedState {
					t.Errorf("interface %s: expected state %q, got %q", iface.Name, expectedState, iface.State)
				}
			}

			// Verify Multus network configurations and default network
			for _, net := range vm.Spec.Template.Spec.Networks {
				if net.NetworkSource.Multus == nil {
					t.Errorf("network %s is missing Multus configuration", net.Name)
					continue
				}
				isDefault := net.NetworkSource.Multus.Default
				if net.Name == tt.wantDefault && !isDefault {
					t.Errorf("network %s expected Default=true, got false", net.Name)
				} else if net.Name != tt.wantDefault && isDefault {
					t.Errorf("network %s expected Default=false, got true", net.Name)
				}
			}

			// Verify migration annotations and static IP annotations are preserved regardless of enabled
			for _, net := range tt.networks {
				liveMigKey := fmt.Sprintf("%s.%s.ovn.kubernetes.io/allow_live_migration", net.SubnetEId, namespace)
				if vm.Spec.Template.ObjectMeta.Annotations[liveMigKey] != "true" {
					t.Errorf("expected live migration annotation for subnet %s", net.SubnetEId)
				}
				if net.IPv4 != "" {
					ipKey := fmt.Sprintf("%s.%s.ovn.kubernetes.io/ip_address", net.SubnetEId, namespace)
					if vm.Spec.Template.ObjectMeta.Annotations[ipKey] != net.IPv4 {
						t.Errorf("expected ip annotation %q, got %q", net.IPv4, vm.Spec.Template.ObjectMeta.Annotations[ipKey])
					}
				}
			}
		})
	}
}

func TestWithNetworks_MACAddress(t *testing.T) {
	const namespace = "prj-test"
	subnet1 := newSubnetUnstructured("sub-1", namespace, "10.0.0.0/24")
	subnet2 := newSubnetUnstructured("sub-2", namespace, "10.0.1.0/24")
	setFakeSubnetWatcher(t, subnet1, subnet2)

	t.Run("omitted MAC leaves interface mac empty and creates no mac annotation", func(t *testing.T) {
		vm := &v1.VirtualMachine{
			Spec: v1.VirtualMachineSpec{
				Template: &v1.VirtualMachineInstanceTemplateSpec{
					ObjectMeta: k8smetav1.ObjectMeta{
						Annotations: make(map[string]string),
					},
				},
			},
		}

		networks := []Network{
			{
				Order:     0,
				SubnetEId: "sub-1",
				Model:     "virtio",
			},
		}

		err := withNetworks(context.Background(), namespace, networks, vm)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(vm.Spec.Template.Spec.Domain.Devices.Interfaces) != 1 {
			t.Fatalf("expected 1 interface, got %d", len(vm.Spec.Template.Spec.Domain.Devices.Interfaces))
		}

		iface := vm.Spec.Template.Spec.Domain.Devices.Interfaces[0]
		if iface.MacAddress != "" {
			t.Errorf("expected empty MacAddress, got %q", iface.MacAddress)
		}

		macKey := fmt.Sprintf("%s.%s.ovn.kubernetes.io/mac_address", "sub-1", namespace)
		if _, exists := vm.Spec.Template.ObjectMeta.Annotations[macKey]; exists {
			t.Errorf("expected no mac_address annotation, but found %q", vm.Spec.Template.ObjectMeta.Annotations[macKey])
		}
	})

	t.Run("valid static MAC sets interface mac and ovn annotation", func(t *testing.T) {
		vm := &v1.VirtualMachine{
			Spec: v1.VirtualMachineSpec{
				Template: &v1.VirtualMachineInstanceTemplateSpec{
					ObjectMeta: k8smetav1.ObjectMeta{
						Annotations: make(map[string]string),
					},
				},
			},
		}

		networks := []Network{
			{
				Order:      0,
				SubnetEId:  "sub-1",
				Model:      "virtio",
				MACAddress: "52:54:00:11:22:33",
			},
			{
				Order:      1,
				SubnetEId:  "sub-2",
				Model:      "virtio",
				MACAddress: "52:54:00:aa:bb:cc",
			},
		}

		err := withNetworks(context.Background(), namespace, networks, vm)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(vm.Spec.Template.Spec.Domain.Devices.Interfaces) != 2 {
			t.Fatalf("expected 2 interfaces, got %d", len(vm.Spec.Template.Spec.Domain.Devices.Interfaces))
		}

		iface0 := vm.Spec.Template.Spec.Domain.Devices.Interfaces[0]
		if iface0.MacAddress != "52:54:00:11:22:33" {
			t.Errorf("expected iface0 MacAddress 52:54:00:11:22:33, got %q", iface0.MacAddress)
		}

		iface1 := vm.Spec.Template.Spec.Domain.Devices.Interfaces[1]
		if iface1.MacAddress != "52:54:00:aa:bb:cc" {
			t.Errorf("expected iface1 MacAddress 52:54:00:aa:bb:cc, got %q", iface1.MacAddress)
		}

		macKey1 := fmt.Sprintf("%s.%s.ovn.kubernetes.io/mac_address", "sub-1", namespace)
		if vm.Spec.Template.ObjectMeta.Annotations[macKey1] != "52:54:00:11:22:33" {
			t.Errorf("expected mac annotation %q, got %q", "52:54:00:11:22:33", vm.Spec.Template.ObjectMeta.Annotations[macKey1])
		}

		macKey2 := fmt.Sprintf("%s.%s.ovn.kubernetes.io/mac_address", "sub-2", namespace)
		if vm.Spec.Template.ObjectMeta.Annotations[macKey2] != "52:54:00:aa:bb:cc" {
			t.Errorf("expected mac annotation %q, got %q", "52:54:00:aa:bb:cc", vm.Spec.Template.ObjectMeta.Annotations[macKey2])
		}
	})

	t.Run("invalid static MAC returns error", func(t *testing.T) {
		vm := &v1.VirtualMachine{
			Spec: v1.VirtualMachineSpec{
				Template: &v1.VirtualMachineInstanceTemplateSpec{
					ObjectMeta: k8smetav1.ObjectMeta{
						Annotations: make(map[string]string),
					},
				},
			},
		}

		networks := []Network{
			{
				Order:      0,
				SubnetEId:  "sub-1",
				Model:      "virtio",
				MACAddress: "invalid-mac",
			},
		}

		err := withNetworks(context.Background(), namespace, networks, vm)
		if err == nil {
			t.Fatalf("expected error for invalid MAC, got nil")
		}
		if !strings.HasPrefix(err.Error(), "invalid network mac") {
			t.Errorf("expected error prefixed 'invalid network mac', got %q", err.Error())
		}
	})

	t.Run("hyphen-delimited static MAC returns error", func(t *testing.T) {
		vm := &v1.VirtualMachine{
			Spec: v1.VirtualMachineSpec{
				Template: &v1.VirtualMachineInstanceTemplateSpec{
					ObjectMeta: k8smetav1.ObjectMeta{
						Annotations: make(map[string]string),
					},
				},
			},
		}

		networks := []Network{
			{
				Order:      0,
				SubnetEId:  "sub-1",
				Model:      "virtio",
				MACAddress: "52-54-00-11-22-33",
			},
		}

		err := withNetworks(context.Background(), namespace, networks, vm)
		if err == nil {
			t.Fatalf("expected error for hyphen-delimited MAC, got nil")
		}
		if !strings.HasPrefix(err.Error(), "invalid network mac") {
			t.Errorf("expected error prefixed 'invalid network mac', got %q", err.Error())
		}
	})
}

func TestWithCloudInit(t *testing.T) {
	tests := []struct {
		name        string
		config      string
		wantPrefix  string
		wantLiteral string
	}{
		{
			name:        "config is applied as received",
			config:      "#cloud-config\nhostname: az1\n",
			wantLiteral: "#cloud-config\nhostname: az1\n",
		},
		{
			name:       "generated password placeholder is replaced",
			config:     "password: <generated_password>",
			wantPrefix: "password: ",
		},
		{
			name:       "every generated password placeholder is replaced",
			config:     "password: <generated_password>\nagain: <generated_password>",
			wantPrefix: "password: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origK8s := config.K8sClient
			t.Cleanup(func() { config.K8sClient = origK8s })
			config.K8sClient = fake.NewSimpleClientset()

			vm := &v1.VirtualMachine{
				ObjectMeta: k8smetav1.ObjectMeta{Name: "vm-1", Namespace: "ns"},
				Spec:       v1.VirtualMachineSpec{Template: &v1.VirtualMachineInstanceTemplateSpec{}},
			}

			err := withCloudInit(context.Background(), vm, CloudInit{Config: tt.config})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			secret, err := config.K8sClient.CoreV1().Secrets("ns").Get(context.Background(), "cloudinit-vm-1", k8smetav1.GetOptions{})
			if err != nil {
				t.Fatalf("secret not created: %v", err)
			}
			userData := secret.StringData[cloudInitDataKey]
			if tt.wantLiteral != "" && userData != tt.wantLiteral {
				t.Fatalf("userData = %q, want %q", userData, tt.wantLiteral)
			}
			if tt.wantPrefix != "" && (!strings.HasPrefix(userData, tt.wantPrefix) || strings.Contains(userData, "<generated_password>")) {
				t.Fatalf("placeholder not replaced: %q", userData)
			}
		})
	}
}

func TestWithDataVolumeDisks_BootOrder(t *testing.T) {
	tests := []struct {
		name  string
		disks []Disk
		want  map[string]uint // disk name -> boot order, absent means none
	}{
		{
			name:  "disks booted in disk order",
			disks: []Disk{{Order: 1, Eid: "b"}, {Order: 0, Eid: "a"}, {Order: 2, Eid: "c"}},
			want:  map[string]uint{"a": 1, "b": 2, "c": 3},
		},
		{
			name:  "doNotBoot disk skipped and following disks keep their position",
			disks: []Disk{{Order: 0, Eid: "a"}, {Order: 1, Eid: "b", DoNotBoot: true}, {Order: 2, Eid: "c"}},
			want:  map[string]uint{"a": 1, "c": 3},
		},
		{
			name:  "cdrom gets a boot order like any disk",
			disks: []Disk{{Order: 0, Eid: "a", DoNotBoot: true}, {Order: 1, Eid: "iso", Cdrom: true, Bus: string(v1.DiskBusSATA)}},
			want:  map[string]uint{"iso": 2},
		},
		{
			name:  "no disk",
			disks: nil,
			want:  map[string]uint{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vm := &v1.VirtualMachine{Spec: v1.VirtualMachineSpec{Template: &v1.VirtualMachineInstanceTemplateSpec{}}}
			if err := withDataVolumeDisks(context.Background(), vm, tt.disks); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			got := map[string]uint{}
			for _, d := range vm.Spec.Template.Spec.Domain.Devices.Disks {
				if d.BootOrder != nil {
					got[d.Name] = *d.BootOrder
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("boot orders = %v, want %v", got, tt.want)
			}
		})
	}
}
