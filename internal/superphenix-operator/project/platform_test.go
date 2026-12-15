package project

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// testPlatform has a public zone on cluster a, a private zone on cluster b, kubernetes by
// Superphenix version from 0.10.0, and backups everywhere.
const testPlatform = `
availabilityZones:
  - fullName: a
    shortName: fr-a
    storageClassMapping:
      default: spx-a.default
    bgpSpeaker:
      enabled: true
      asn: 64895
  - fullName: b
    shortName: fr-b
    private: true
    organizationWhitelist:
      - ` + testOrgaID + `
products:
  kubernetes:
    spxVersions:
      "0.11.0":
        chart:
          repoURL: ghcr.io/super-phenix/charts
          chart: sfs-kaas
          targetRevision: "0.11.0"
        versions:
          - version: v1.36.3
          - version: v1.35.5
      "0.10.0":
        chart:
          repoURL: ghcr.io/super-phenix/charts
          chart: sfs-kaas
          targetRevision: "0.10.0"
        versions:
          - version: v1.35.5
            chart:
              repoURL: git.test/kaas.git
              path: .
              targetRevision: main
    values:
      deviceMapping:
        gpu: nvidia.com/default
    protectedKeys:
      - clusterDefaults
  backups:
    chart:
      repoURL: ghcr.io/super-phenix/charts
      chart: sfs-baas
      targetRevision: "0.2.1"
`

// platformConfigMap returns the platform ConfigMap of newTestReconciler holding config.
func platformConfigMap(config string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "platform", Namespace: "spx"},
		Data:       map[string]string{PlatformConfigMapKey: config},
	}
}

func mustParsePlatform(t *testing.T, config string) *platformConfig {
	t.Helper()
	platform, err := parsePlatformConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	return platform
}

func TestZoneFieldsAreValues(t *testing.T) {
	zone := mustParsePlatform(t, testPlatform).AvailabilityZones[0]
	if zone.FullName != "a" || zone.ShortName != "fr-a" || zone.Private {
		t.Errorf("zone = %+v", zone)
	}
	if len(zone.Values) != 2 || zone.Values["storageClassMapping"] == nil || zone.Values["bgpSpeaker"] == nil {
		t.Errorf("values = %v, want storageClassMapping and bgpSpeaker", zone.Values)
	}
}

func TestPlatformZones(t *testing.T) {
	platform := mustParsePlatform(t, testPlatform)
	offered := func(zone platformZone) []string {
		products := make([]string, 0, len(zone.Products))
		for key, product := range zone.Products {
			products = append(products, key+"@"+product.Chart.TargetRevision)
		}
		slices.Sort(products)
		return products
	}

	t.Run("Superphenix version", func(t *testing.T) {
		for version, want := range map[string][]string{
			"0.11.0":       {"backups@0.2.1", "kubernetes@0.11.0"},
			"0.12.3":       {"backups@0.2.1", "kubernetes@0.11.0"},
			"v0.10.4-rc.1": {"backups@0.2.1", "kubernetes@0.10.0"},
			"0.11.0-rc.1":  {"backups@0.2.1", "kubernetes@0.11.0"}, // pre-releases count as their release
			"0.9.0":        {"backups@0.2.1"},                      // no kubernetes profile applies
			"":             {"backups@0.2.1"},                      // unknown version
		} {
			zones, unavailable := platform.zones(testOrgaID, []zoneTarget{{Cluster: "a", Destination: "in-cluster", Version: version}})
			if len(zones) != 1 || len(unavailable) != 0 {
				t.Fatalf("%s: zones %+v, unavailable %v", version, zones, unavailable)
			}
			if got := offered(zones[0]); !slices.Equal(got, want) {
				t.Errorf("%s: products %v, want %v", version, got, want)
			}
		}
	})

	t.Run("profile versions", func(t *testing.T) {
		zones, _ := platform.zones(testOrgaID, []zoneTarget{{Cluster: "a", Version: "0.10.0"}})
		kubernetes := zones[0].Products["kubernetes"]
		if len(kubernetes.Versions) != 1 || kubernetes.Versions["v1.35.5"].Chart.Path != "." {
			t.Errorf("versions = %+v, want those of the 0.10.0 profile", kubernetes.Versions)
		}
		if kubernetes.Values["deviceMapping"] == nil || !slices.Equal(kubernetes.ProtectedKeys, []string{"clusterDefaults"}) {
			t.Errorf("kubernetes = %+v, want its values and protected keys", kubernetes)
		}
	})

	t.Run("zones of the project", func(t *testing.T) {
		zones, unavailable := platform.zones(testOrgaID, []zoneTarget{
			{Cluster: "b", Destination: "b"},
			{Cluster: "a", Destination: "in-cluster"},
			{Cluster: "c", Destination: "c"},
		})
		if len(zones) != 2 || zones[0].Name != "fr-b" || zones[0].Destination != "b" || zones[1].Name != "fr-a" {
			t.Errorf("zones = %+v, want fr-b then fr-a", zones)
		}
		if zones[1].Values["bgpSpeaker"] == nil || zones[0].Values != nil {
			t.Errorf("zone values = %v and %v", zones[1].Values, zones[0].Values)
		}
		if !slices.Equal(unavailable, []string{"c (not in the platform configuration)"}) {
			t.Errorf("unavailable = %v", unavailable)
		}
	})

	t.Run("private zone", func(t *testing.T) {
		zones, unavailable := platform.zones("another-organization", []zoneTarget{{Cluster: "a"}, {Cluster: "b"}})
		if len(zones) != 1 || zones[0].Name != "fr-a" {
			t.Errorf("zones = %+v, want only the public one", zones)
		}
		if !slices.Equal(unavailable, []string{"b (private, the organization is not whitelisted)"}) {
			t.Errorf("unavailable = %v", unavailable)
		}
	})

	t.Run("no zone", func(t *testing.T) {
		zones, _ := platform.zones(testOrgaID, nil)
		if zones == nil {
			t.Error("zones must be an empty list, which replaces the zones of the values repository")
		}
	})
}

func TestInvalidPlatform(t *testing.T) {
	chart := "{repoURL: r, chart: c, targetRevision: '1'}"
	for _, tc := range []struct{ config, want string }{
		{config: "availabilityZones: {}", want: "cannot unmarshal"},
		{config: "availabilityZones: [{shortName: x}]", want: "availabilityZones[0].fullName must be set"},
		{config: "availabilityZones: [{fullName: x}]", want: "availabilityZones[0].shortName must be set"},
		{config: "availabilityZones: [{fullName: x, shortName: Not_A_Label}]", want: `shortName "Not_A_Label"`},
		{config: "availabilityZones: [{fullName: x, shortName: a}, {fullName: x, shortName: b}]", want: `fullName: "x" is used by another zone`},
		{config: "availabilityZones: [{fullName: x, shortName: a}, {fullName: z, shortName: a}]", want: `shortName: "a" is used by another zone`},
		{config: "products: {p: {}}", want: "products.p must set chart or spxVersions"},
		{config: "products: {p: {chart: {repoURL: r}}}", want: "products.p.chart must set repoURL and targetRevision"},
		{config: "products: {p: {chart: {repoURL: r, targetRevision: '1'}}}", want: "products.p.chart must set either chart or path"},
		{config: "products: {p: {chart: " + chart + ", versions: [{version: v1, chart: {repoURL: r}}]}}", want: "products.p.versions[0].chart must set"},
		{config: "products: {p: {chart: " + chart + ", versions: [{chart: " + chart + "}]}}", want: "products.p.versions[0].version must be set"},
		{config: "products: {p: {chart: " + chart + ", versions: [{version: v1}, {version: v1}]}}", want: `products.p.versions[1]: version "v1" is listed twice`},
		{config: "products: {p: {spxVersions: {latest: {chart: " + chart + "}}}}", want: `products.p.spxVersions["latest"]: key must be a semantic version`},
		{config: "products: {p: {spxVersions: {0.1.0: {chart: " + chart + "}, v0.1.0: {chart: " + chart + "}}}}", want: "same version as"},
		{config: "products: {p: {spxVersions: {0.1.0: {}}}}", want: `products.p.spxVersions["0.1.0"].chart must be set`},
	} {
		_, err := parsePlatformConfig(tc.config)
		if !errors.Is(err, errPlatformInvalid) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want %q", tc.config, err, tc.want)
		}
	}
	if _, err := parsePlatformConfig(""); err != nil {
		t.Errorf("an empty platform is valid: %v", err)
	}
}

func TestReadPlatformConfig(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		configMap string
		objects   []client.Object
		want      error
	}{
		"not configured": {want: errPlatformNotConfigured},
		"missing":        {configMap: "platform", want: errPlatformNotConfigured},
		"invalid":        {configMap: "platform", objects: []client.Object{platformConfigMap("products: []")}, want: errPlatformInvalid},
		"valid":          {configMap: "platform", objects: []client.Object{platformConfigMap(testPlatform)}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestReconciler(t, tc.objects...)
			r.PlatformConfigMap = tc.configMap
			platform, err := r.platformConfig(ctx)
			if !errors.Is(err, tc.want) || (err == nil && len(platform.AvailabilityZones) != 2) {
				t.Errorf("platform %+v, error %v, want %v", platform, err, tc.want)
			}
		})
	}
}

// TestPlatformChartDefaults checks that the platform the superphenix-operator chart configures by
// default is valid.
func TestPlatformChartDefaults(t *testing.T) {
	data, err := os.ReadFile("../../../components/system/superphenix-operator/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Config struct {
			GitOps struct {
				Platform any `json:"platform"`
			} `json:"gitops"`
		} `json:"config"`
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	platform, err := yaml.Marshal(values.Config.GitOps.Platform)
	if err != nil {
		t.Fatal(err)
	}
	config := mustParsePlatform(t, string(platform))
	for _, product := range []string{"kubernetes", "backups", "iaas"} {
		if _, ok := config.Products[product].offer("0.11.0"); !ok {
			t.Errorf("%s is not offered by default", product)
		}
	}
}
