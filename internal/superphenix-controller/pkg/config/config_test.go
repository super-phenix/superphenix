package config

import (
	"maps"
	"net"
	"reflect"
	"strings"
	"testing"
)

// loadTestDefaults resets Global and loads the hardcoded defaults.
func loadTestDefaults(t *testing.T) {
	t.Helper()

	Global = Config{}
	v.SetConfigType("yaml")
	if err := LoadDefaults(); err != nil {
		t.Fatalf("LoadDefaults() returned an unexpected error: %v", err)
	}
}

// loadTestUserConfig loads raw as the user supplied config.yaml.
func loadTestUserConfig(t *testing.T, raw string) error {
	t.Helper()

	if err := v.ReadConfig(strings.NewReader(raw)); err != nil {
		t.Fatalf("ReadConfig() returned an unexpected error: %v", err)
	}
	return v.Unmarshal(&Global)
}

// TestConfigCaseSensitiveKeys guards against viper lowercasing the keys of
// the annotation and label entry lists.
func TestConfigCaseSensitiveKeys(t *testing.T) {
	defaultAnnotations := map[string]string{
		"v1.multus-cni.io/default-network":   "kube-system/system-isolated-egress",
		"cdi.kubevirt.io/allowClaimAdoption": "true",
	}
	defaultLabels := KeyValueList{
		{Key: "app.kubernetes.io/name", Value: "sfs-kaas"},
		{Key: "app.kubernetes.io/name", Value: "sfs-dbaas-postgresql"},
	}

	tests := []struct {
		name            string
		raw             string
		wantAnnotations map[string]string
		wantLabels      KeyValueList
		wantMtu         int
		wantMtuAuto     bool
	}{
		{
			name:            "defaults preserve key case",
			raw:             "azName: az1\n",
			wantAnnotations: defaultAnnotations,
			wantLabels:      defaultLabels,
			wantMtuAuto:     true,
		},
		{
			name: "user annotations preserve key case and replace the defaults",
			raw: `
productsConfig:
  datavolume:
    defaultAnnotations:
      - key: "my.custom/Annotation"
        value: "yes"
`,
			wantAnnotations: map[string]string{"my.custom/Annotation": "yes"},
			wantLabels:      defaultLabels,
			wantMtuAuto:     true,
		},
		{
			name: "user labels preserve key case and replace the defaults",
			raw: `
disableEditionForResourcesByLabels:
  - key: "superphenix.net/managedBy"
    value: "operator"
`,
			wantAnnotations: defaultAnnotations,
			wantLabels:      KeyValueList{{Key: "superphenix.net/managedBy", Value: "operator"}},
			wantMtuAuto:     true,
		},
		{
			name: "user mtu override",
			raw: `
productsConfig:
  subnets:
    mtu: 1400
    mtuAutodetection: false
`,
			wantAnnotations: defaultAnnotations,
			wantLabels:      defaultLabels,
			wantMtu:         1400,
			wantMtuAuto:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loadTestDefaults(t)

			if tt.wantMtu == 0 {
				tt.wantMtu = 1500
			}

			if err := loadTestUserConfig(t, tt.raw); err != nil {
				t.Fatalf("Unmarshal() returned an unexpected error: %v", err)
			}

			if got := Global.ProductsConfig.Subnets.Mtu; got != tt.wantMtu {
				t.Errorf("mtu = %d, want %d", got, tt.wantMtu)
			}
			if got := Global.ProductsConfig.Subnets.MtuAutodetection; got != tt.wantMtuAuto {
				t.Errorf("mtuAutodetection = %v, want %v", got, tt.wantMtuAuto)
			}

			if got := Global.ProductsConfig.Datavolume.DefaultAnnotations.Map(); !maps.Equal(got, tt.wantAnnotations) {
				t.Errorf("datavolume annotations = %v, want %v", got, tt.wantAnnotations)
			}
			if got := Global.DisableEditionForResourcesByLabels; !reflect.DeepEqual(got, tt.wantLabels) {
				t.Errorf("disableEditionForResourcesByLabels = %v, want %v", got, tt.wantLabels)
			}
		})
	}
}

func TestDeviceMappingLoad(t *testing.T) {
	const (
		rtxDevice = "nvidia.com/GB202GL_RTX_PRO_6000_BLACKWELL_SERVER_EDITION"
		rtxClass  = "nvidia-rtx-pro-6000-bse"
		lowered   = "nvidia-rtx"
	)

	tests := []struct {
		name string
		raw  string
		want map[string]GpuClassEntry
	}{
		{
			name: "defaults to an empty mapping",
			raw:  "azName: az1\n",
			want: nil,
		},
		{
			name: "entry keeps device name case and fills the id",
			raw: `
productsConfig:
  compute:
    deviceMapping:
      nvidia-rtx-pro-6000-bse:
        deviceName: "` + rtxDevice + `"
        displayName: "NVIDIA RTX PRO 6000 Blackwell Server Edition"
`,
			want: map[string]GpuClassEntry{
				rtxClass: {ID: rtxClass, DisplayName: "NVIDIA RTX PRO 6000 Blackwell Server Edition", DeviceName: rtxDevice},
			},
		},
		{
			name: "empty display name falls back to the id",
			raw: `
productsConfig:
  compute:
    deviceMapping:
      nvidia-rtx-pro-6000-bse:
        deviceName: "` + rtxDevice + `"
`,
			want: map[string]GpuClassEntry{
				rtxClass: {ID: rtxClass, DisplayName: rtxClass, DeviceName: rtxDevice},
			},
		},
		{
			name: "entry without device name is dropped",
			raw: `
productsConfig:
  compute:
    deviceMapping:
      broken:
        displayName: "Broken"
      nvidia-rtx-pro-6000-bse:
        deviceName: "` + rtxDevice + `"
`,
			want: map[string]GpuClassEntry{
				rtxClass: {ID: rtxClass, DisplayName: rtxClass, DeviceName: rtxDevice},
			},
		},
		{
			name: "class keys are lowercased by the loader",
			raw: `
productsConfig:
  compute:
    deviceMapping:
      NVIDIA-RTX:
        deviceName: "` + rtxDevice + `"
`,
			want: map[string]GpuClassEntry{
				lowered: {ID: lowered, DisplayName: lowered, DeviceName: rtxDevice},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loadTestDefaults(t)
			if err := loadTestUserConfig(t, tt.raw); err != nil {
				t.Fatalf("Unmarshal() returned an unexpected error: %v", err)
			}
			populateCatalogIDs()

			got := Global.ProductsConfig.Compute.DeviceMapping
			if len(got) == 0 && len(tt.want) == 0 {
				return // viper may decode "{}" as nil; both mean no GPU class
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("deviceMapping = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestSubnetCidrsLoad(t *testing.T) {
	defaults := []string{
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
		"224.0.0.0/4", "240.0.0.0/4", "fc00::/7", "64:ff9b:1::/48",
	}

	defaultReserved := []string{"198.18.0.0/16", "fd00:169:254::/48", "fd00:100::/96", "fc00:100::/96"}

	tests := []struct {
		name         string
		raw          string
		want         []string
		wantReserved []string
		wantErr      bool
	}{
		{
			name:         "defaults",
			raw:          "azName: az1\n",
			want:         defaults,
			wantReserved: defaultReserved,
		},
		{
			name: "user reserved list replaces the defaults",
			raw: `
productsConfig:
  subnets:
    reservedCidrs:
      - 10.32.0.0/16
`,
			want:         defaults,
			wantReserved: []string{"10.32.0.0/16"},
		},
		{
			name: "empty reserved list is accepted",
			raw: `
productsConfig:
  subnets:
    reservedCidrs: []
`,
			want:         defaults,
			wantReserved: []string{},
		},
		{
			name: "invalid reserved CIDR is rejected",
			raw: `
productsConfig:
  subnets:
    reservedCidrs:
      - not-a-cidr
`,
			wantErr: true,
		},
		{
			name: "user list replaces the defaults",
			raw: `
productsConfig:
  subnets:
    allowedCidrs:
      - 100.64.0.0/10
      - 2001:db8::/32
`,
			want:         []string{"100.64.0.0/10", "2001:db8::/32"},
			wantReserved: defaultReserved,
		},
		{
			name: "invalid CIDR is rejected",
			raw: `
productsConfig:
  subnets:
    allowedCidrs:
      - not-a-cidr
`,
			wantErr: true,
		},
		{
			name: "empty list is rejected",
			raw: `
productsConfig:
  subnets:
    allowedCidrs: []
`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loadTestDefaults(t)
			if err := loadTestUserConfig(t, tt.raw); err != nil {
				t.Fatalf("Unmarshal() returned an unexpected error: %v", err)
			}

			err := parseSubnetCidrs()
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseSubnetCidrs() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}

			subnets := Global.ProductsConfig.Subnets
			if got := networkStrings(subnets.AllowedNetworks); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("allowed networks = %v, want %v", got, tt.want)
			}
			if got := networkStrings(subnets.ReservedNetworks); !reflect.DeepEqual(got, tt.wantReserved) {
				t.Errorf("reserved networks = %v, want %v", got, tt.wantReserved)
			}
		})
	}
}

func networkStrings(networks []*net.IPNet) []string {
	out := make([]string, 0, len(networks))
	for _, n := range networks {
		out = append(out, n.String())
	}
	return out
}
