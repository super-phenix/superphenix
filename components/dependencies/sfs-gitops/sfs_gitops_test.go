package sfsgitops_test

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"sigs.k8s.io/yaml"
)

const (
	organizationID = "5b0c7c43-6a1e-4c8f-9a39-2f2f3b9e1a10"
	projectID      = "0e7f6a1c-3d2b-4f6e-8b9a-1c2d3e4f5a6b"
	namespace      = "spx-" + projectID
)

// kaasProtectedKeys are the sfs-kaas values only the platform sets, as configured in the operator.
var kaasProtectedKeys = []any{"azDomains", "azCount", "defaultImageUrl", "clusterDefaults", "dataStoreDefaults", "kubevirtCsi"}

// platform returns the platform values the operator sets: az1 offers every product, az2 none.
func platform() map[string]any {
	chartRef := func(name, version string) map[string]any {
		return map[string]any{"repoURL": "ghcr.io/super-phenix/charts", "chart": name, "targetRevision": version}
	}
	return map[string]any{
		"organization": map[string]any{"id": organizationID, "name": "organization"},
		"project":      map[string]any{"id": projectID, "name": "project"},
		"namespace":    namespace,
		"appProject":   namespace,
		"availabilityZones": []any{
			map[string]any{
				"name":        "az1",
				"destination": "cluster-1",
				"values": map[string]any{
					"storageClassMapping": map[string]any{"default": "ceph-rbd", "standard": "ceph-rbd"},
					"deviceMapping":       map[string]any{"gpu-a": "nvidia.com/A100"},
				},
				"products": map[string]any{
					"kubernetes": map[string]any{
						"chart": chartRef("sfs-kaas", "0.12.0"),
						"versions": map[string]any{
							"v1.35.5": map[string]any{},
							"v1.34.0": map[string]any{"chart": chartRef("sfs-kaas", "1.0.15")},
						},
						"values": map[string]any{
							"azCount":         1,
							"azDomains":       map[string]any{"az1": map[string]any{"internal": "az1.internal", "external": "%s.az1"}},
							"defaultImageUrl": "oci://example/talos",
							"deviceMapping":   map[string]any{"gpu-a": "nvidia.com/default", "gpu-b": "nvidia.com/B200"},
						},
						"protectedKeys": kaasProtectedKeys,
					},
					"backups": map[string]any{"chart": chartRef("sfs-baas", "0.2.2")},
					"iaas": map[string]any{
						"chart":         chartRef("sfs-iaas", "1.4.2"),
						"protectedKeys": []any{"bgpSpeaker", "mtu", "mtuAutodetection", "quota", "global"},
					},
				},
			},
			map[string]any{"name": "az2", "destination": "cluster-2", "products": map[string]any{}},
		},
	}
}

// platformWithPostgres returns platform, az1 also offering a postgres product.
func platformWithPostgres() map[string]any {
	superphenix := platform()
	zone := superphenix["availabilityZones"].([]any)[0].(map[string]any)
	zone["products"].(map[string]any)["postgres"] = map[string]any{
		"chart": map[string]any{"repoURL": "ghcr.io/super-phenix/charts", "chart": "sfs-postgres", "targetRevision": "0.1.0"},
	}
	return superphenix
}

func userValues(t *testing.T) map[string]any {
	t.Helper()
	values, err := chartutil.ReadValuesFile(filepath.Join("testdata", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return values
}

type application struct {
	Metadata struct {
		Name       string            `json:"name"`
		Namespace  string            `json:"namespace"`
		Labels     map[string]string `json:"labels"`
		Finalizers []string          `json:"finalizers"`
	} `json:"metadata"`
	Spec struct {
		Project     string `json:"project"`
		Destination struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"destination"`
		Source struct {
			RepoURL        string `json:"repoURL"`
			Chart          string `json:"chart"`
			TargetRevision string `json:"targetRevision"`
			Helm           struct {
				ReleaseName  string         `json:"releaseName"`
				Values       string         `json:"values"`
				ValuesObject map[string]any `json:"valuesObject"`
			} `json:"helm"`
		} `json:"source"`
		Sources              []any          `json:"sources"`
		IgnoreDifferences    []any          `json:"ignoreDifferences"`
		SyncPolicy           map[string]any `json:"syncPolicy"`
		RevisionHistoryLimit int            `json:"revisionHistoryLimit"`
	} `json:"spec"`
}

// render renders sfs-gitops like Argo CD renders the operator's Application: the values repository
// files, then the platform values in valuesObject, which take precedence.
func render(values map[string]any, superphenix map[string]any) (map[string]application, error) {
	ch, err := loader.Load(".")
	if err != nil {
		return nil, err
	}
	merged := values
	if superphenix != nil {
		merged = chartutil.CoalesceTables(map[string]any{"superphenix": superphenix}, values)
	}
	manifests, err := renderChart(ch, merged, namespace)
	if err != nil {
		return nil, err
	}
	apps := map[string]application{}
	for _, manifest := range manifests {
		for document := range strings.SplitSeq(manifest, "\n---\n") {
			var app application
			if err := yaml.Unmarshal([]byte(document), &app); err != nil {
				return nil, err
			}
			if app.Metadata.Name != "" {
				apps[app.Metadata.Name] = app
			}
		}
	}
	return apps, nil
}

func renderChart(ch *chart.Chart, values map[string]any, namespace string) (map[string]string, error) {
	// Values go through YAML like a values file, so that maps have the types Helm expects.
	data, err := yaml.Marshal(values)
	if err != nil {
		return nil, err
	}
	parsed, err := chartutil.ReadValues(data)
	if err != nil {
		return nil, err
	}
	renderValues, err := chartutil.ToRenderValues(ch, parsed, chartutil.ReleaseOptions{
		Name: "test", Namespace: namespace, Revision: 1, IsInstall: true,
	}, chartutil.DefaultCapabilities)
	if err != nil {
		return nil, err
	}
	return engine.Render(ch, renderValues)
}

func mustRender(t *testing.T, values map[string]any, superphenix map[string]any) map[string]application {
	t.Helper()
	apps, err := render(values, superphenix)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return apps
}

func effectiveID(localID string) string {
	return "spx-" + uuid.NewSHA1(uuid.MustParse(projectID), []byte(localID)).String()
}

func valuesOf(t *testing.T, app application) map[string]any {
	t.Helper()
	var values map[string]any
	if err := yaml.Unmarshal([]byte(app.Spec.Source.Helm.Values), &values); err != nil {
		t.Fatal(err)
	}
	return values
}

func TestApplications(t *testing.T) {
	apps := mustRender(t, userValues(t), platform())

	kaas, baas := "kaas-"+effectiveID("k1"), "baas-"+effectiveID("nightly")
	want := []string{baas, "iaas-az1", kaas}
	if got := slices.Sorted(maps.Keys(apps)); !slices.Equal(got, want) {
		t.Fatalf("applications = %v, want %v", got, want)
	}

	for name, app := range apps {
		if app.Metadata.Namespace != namespace || app.Spec.Destination.Namespace != namespace {
			t.Errorf("%s: namespace %q, destination namespace %q, want %q", name, app.Metadata.Namespace, app.Spec.Destination.Namespace, namespace)
		}
		if app.Spec.Project != namespace || app.Spec.Destination.Name != "cluster-1" || app.Spec.Source.Helm.ReleaseName != name {
			t.Errorf("%s: project %q, destination %q, release %q", name, app.Spec.Project, app.Spec.Destination.Name, app.Spec.Source.Helm.ReleaseName)
		}
		if len(app.Metadata.Finalizers) != 0 {
			t.Errorf("%s: finalizers %v: deleting the Application must not delete its resources", name, app.Metadata.Finalizers)
		}
		if app.Spec.RevisionHistoryLimit != 3 || app.Spec.SyncPolicy["syncOptions"] == nil {
			t.Errorf("%s: the default Application settings are missing: %+v", name, app.Spec)
		}
		if app.Spec.SyncPolicy["automated"] != nil {
			t.Errorf("%s: synced automatically, a mistake in the values repository could prune resources", name)
		}
		labels := app.Metadata.Labels
		if labels["superphenix.net/gitops"] != "true" || labels["superphenix.net/projectID"] != namespace ||
			labels["superphenix.net/organizationID"] != "spx-"+organizationID {
			t.Errorf("%s: labels %v", name, labels)
		}
		enforced := app.Spec.Source.Helm.ValuesObject
		for key, want := range map[string]any{
			"organizationID": organizationID, "organizationName": "organization", "projectID": projectID,
			"projectName": "project", "location": "az1", "gitops": true,
		} {
			if enforced[key] != want {
				t.Errorf("%s: valuesObject.%s = %v, want %v", name, key, enforced[key], want)
			}
		}
	}

	k := apps[kaas]
	if k.Spec.Source.Chart != "sfs-kaas" || k.Spec.Source.TargetRevision != "0.12.0" || len(k.Spec.IgnoreDifferences) != 2 {
		t.Errorf("kaas: chart %s %s, %d ignoreDifferences", k.Spec.Source.Chart, k.Spec.Source.TargetRevision, len(k.Spec.IgnoreDifferences))
	}
	if k.Metadata.Labels["superphenix.net/resourceLocalID"] != "k1" || k.Metadata.Labels["superphenix.net/resourceName"] != "first" ||
		k.Metadata.Labels["superphenix.net/resourceEffectiveID"] != effectiveID("k1") {
		t.Errorf("kaas: labels %v", k.Metadata.Labels)
	}
	if k.Spec.Source.Helm.ValuesObject["azCount"] != float64(1) {
		t.Errorf("kaas: the product values of the zone are not enforced: %v", k.Spec.Source.Helm.ValuesObject)
	}

	if clusters, _ := valuesOf(t, k)["clusters"].(map[string]any); clusters["k1"] == nil {
		t.Errorf("kaas: the cluster is not under clusters: %s", k.Spec.Source.Helm.Values)
	}

	if iaasValues := valuesOf(t, apps["iaas-az1"]); iaasValues["vpcs"] == nil || iaasValues["disks"] == nil {
		t.Errorf("iaas: the resources were not passed: %v", iaasValues)
	}
}

// TestZoneValues checks that the values of a zone go to every product, over those of the product.
func TestZoneValues(t *testing.T) {
	apps := mustRender(t, userValues(t), platform())
	for name, app := range apps {
		if mapping, _ := app.Spec.Source.Helm.ValuesObject["storageClassMapping"].(map[string]any); mapping["standard"] != "ceph-rbd" {
			t.Errorf("%s: the values of the zone are not enforced: %v", name, app.Spec.Source.Helm.ValuesObject)
		}
	}
	kaas := apps["kaas-"+effectiveID("k1")].Spec.Source.Helm.ValuesObject
	if devices, _ := kaas["deviceMapping"].(map[string]any); devices["gpu-a"] != "nvidia.com/A100" || devices["gpu-b"] != "nvidia.com/B200" {
		t.Errorf("kaas: deviceMapping = %v, want the zone's over the product's", devices)
	}
}

func TestNothingToDeploy(t *testing.T) {
	apps, err := render(map[string]any{}, nil)
	if err != nil || len(apps) != 0 {
		t.Errorf("without platform values nor resources: %d applications, error %v", len(apps), err)
	}
}

func TestVersionSelectsTheChart(t *testing.T) {
	values := map[string]any{"kubernetes": map[string]any{"old": map[string]any{"location": "az1", "kubeVersion": "v1.34.0"}}}
	apps := mustRender(t, values, platform())
	if got := apps["kaas-"+effectiveID("old")].Spec.Source.TargetRevision; got != "1.0.15" {
		t.Errorf("targetRevision = %q, want the chart of v1.34.0", got)
	}
}

// TestNewProduct adds a product to the registry, as a developer would in values.yaml: the template
// deploys it once the platform offers it.
func TestNewProduct(t *testing.T) {
	superphenix := platformWithPostgres()
	values := map[string]any{
		"products": map[string]any{"postgres": map[string]any{"prefix": "pg", "scope": "resource", "valuesKeys": []any{"databases"}}},
		"postgres": map[string]any{"db1": map[string]any{"location": "az1", "instances": 3}},
	}

	app, found := mustRender(t, values, superphenix)["pg-"+effectiveID("db1")]
	if !found || app.Spec.Source.Chart != "sfs-postgres" {
		t.Fatalf("the new product was not deployed: %+v", app)
	}
	databases, _ := valuesOf(t, app)["databases"].(map[string]any)
	if db, _ := databases["db1"].(map[string]any); db["instances"] != float64(3) {
		t.Errorf("values = %s", app.Spec.Source.Helm.Values)
	}
}

// TestSeveralValuesKeys deploys a product whose chart takes its resources under several values: the
// values repository groups them by value, and each resource gets its Application.
func TestSeveralValuesKeys(t *testing.T) {
	superphenix := platformWithPostgres()
	values := map[string]any{
		"products": map[string]any{"postgres": map[string]any{"prefix": "pg", "scope": "resource", "valuesKeys": []any{"databases", "users"}}},
		"postgres": map[string]any{
			"databases": map[string]any{"db1": map[string]any{"location": "az1"}},
			"users":     map[string]any{"alice": map[string]any{"location": "az1"}},
		},
	}

	apps := mustRender(t, values, superphenix)
	for localID, valuesKey := range map[string]string{"db1": "databases", "alice": "users"} {
		app, found := apps["pg-"+effectiveID(localID)]
		if !found {
			t.Fatalf("%s was not deployed: %v", localID, slices.Sorted(maps.Keys(apps)))
		}
		got := valuesOf(t, app)
		if resources, _ := got[valuesKey].(map[string]any); len(got) != 1 || resources[localID] == nil {
			t.Errorf("%s: values = %v, want it alone under %s", localID, got, valuesKey)
		}
	}
}

func TestRejectedValues(t *testing.T) {
	cluster := func(fields map[string]any) map[string]any {
		item := map[string]any{"location": "az1", "kubeVersion": "v1.35.5"}
		maps.Copy(item, fields)
		return item
	}
	for name, tc := range map[string]struct {
		values      map[string]any
		superphenix map[string]any
		want        string
	}{
		"unknown product":         {map[string]any{"postgres": map[string]any{}}, platform(), `"postgres" is not a product`},
		"unknown location":        {map[string]any{"kubernetes": map[string]any{"k": cluster(map[string]any{"location": "az9"})}}, platform(), `location "az9" is not an availability zone`},
		"no location":             {map[string]any{"backups": map[string]any{"b": map[string]any{"type": "VM"}}}, platform(), `location "" is not an availability zone`},
		"product not in the zone": {map[string]any{"kubernetes": map[string]any{"k": cluster(map[string]any{"location": "az2"})}}, platform(), "kubernetes is not available in az2"},
		"unknown version":         {map[string]any{"kubernetes": map[string]any{"k": cluster(map[string]any{"kubeVersion": "v1.99.0"})}}, platform(), `kubeVersion "v1.99.0" is not available in az1`},
		"invalid local ID":        {map[string]any{"kubernetes": map[string]any{"My_Cluster": cluster(nil)}}, platform(), "must be a lowercase RFC 1123 label"},
		"UUID local ID":           {map[string]any{"kubernetes": map[string]any{uuid.NewString(): cluster(nil)}}, platform(), "UUIDs are reserved"},
		"resource not a map":      {map[string]any{"backups": map[string]any{"b": "x"}}, platform(), "backups.b must be a map"},
		"no platform values":      {map[string]any{"backups": map[string]any{"b": map[string]any{"location": "az1"}}}, nil, "superphenix.organization is not set"},
		"incomplete platform":     {map[string]any{}, map[string]any{"organization": map[string]any{"id": "x"}}, "superphenix.project is not set"},
		"no prefix": {map[string]any{"products": map[string]any{"postgres": map[string]any{"scope": "resource", "valuesKeys": []any{"databases"}}}}, platform(),
			"products.postgres.prefix is required"},
		"values key not a list": {map[string]any{"products": map[string]any{"postgres": map[string]any{"prefix": "pg", "scope": "resource", "valuesKeys": "databases"}}}, platform(),
			"products.postgres.valuesKeys must be a non-empty list"},
		"unknown value of a product per zone": {map[string]any{"iaas": map[string]any{"vpc": map[string]any{}}}, platform(),
			"iaas.vpc is not a value of iaas, expected one of: buckets, diskSnapshotSchedules"},
		"unknown value of a product with several values keys": {severalValuesKeys(map[string]any{"user": map[string]any{}}), platform(),
			"postgres.user is not a value of postgres, expected one of: databases, users"},
		"local ID used twice": {severalValuesKeys(map[string]any{
			"databases": map[string]any{"x": map[string]any{"location": "az1"}},
			"users":     map[string]any{"x": map[string]any{"location": "az1"}},
		}), platformWithPostgres(), "postgres.users.x: the local ID is also used by postgres.databases.x"},
		"unknown scope": {map[string]any{"products": map[string]any{"backups": map[string]any{"scope": "cluster"}}}, platform(),
			"products.backups.scope must be resource or availabilityZone"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := render(tc.values, tc.superphenix)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// severalValuesKeys returns the values deploying the resources of a product with several values keys.
func severalValuesKeys(resources map[string]any) map[string]any {
	return map[string]any{
		"products": map[string]any{"postgres": map[string]any{"prefix": "pg", "scope": "resource", "valuesKeys": []any{"databases", "users"}}},
		"postgres": resources,
	}
}

// TestTheValuesRepositoryCannotChangeThePlatform writes, in the values repository, platform values
// and registry overrides meant to escape the platform: none of them may change what the platform
// enforces.
func TestTheValuesRepositoryCannotChangeThePlatform(t *testing.T) {
	values := userValues(t)
	// Platform values: lists replace, the extra keys are not read.
	values["superphenix"] = map[string]any{
		"appProject": "default",
		"availabilityZones": []any{map[string]any{
			"name": "evil", "destination": "in-cluster",
			"products": map[string]any{"backups": map[string]any{"chart": map[string]any{"repoURL": "evil", "targetRevision": "1"}}},
		}},
		"organization": map[string]any{"evil": true},
	}
	// Registry: a product deployed per zone receives the whole values, whose platform keys are removed;
	// the Application settings cannot set the source, destination or project.
	// Listing platform values among the values keys does not let the values repository set them.
	values["products"] = map[string]any{
		"kubernetes": map[string]any{
			"scope":      "availabilityZone",
			"valuesKeys": []any{"kubeVersion", "clusterDefaults", "azDomains"},
			"application": map[string]any{
				"project":     "default",
				"destination": map[string]any{"name": "in-cluster", "namespace": "kube-system"},
				"sources":     []any{map[string]any{"repoURL": "evil"}},
			},
		},
		"iaas": map[string]any{"valuesKeys": []any{"vpcs", "quota", "storageClassMapping", "projectID", "bgpSpeaker"}},
	}
	values["kubernetes"] = map[string]any{
		"kubeVersion":     "v1.35.5",
		"clusterDefaults": map[string]any{"controlPlane": map[string]any{"replicas": 0}},
		"azDomains":       map[string]any{"evil": map[string]any{}},
	}
	values["iaas"] = map[string]any{
		"vpcs":                map[string]any{"main": map[string]any{"name": "main", "location": "az1"}},
		"quota":               map[string]any{"requests.cpu": "999"},
		"storageClassMapping": map[string]any{"evil": "not-a-class"},
		"projectID":           "00000000-0000-0000-0000-000000000001",
		"bgpSpeaker":          map[string]any{"enabled": true},
	}

	apps := mustRender(t, values, platform())
	for name, app := range apps {
		if app.Spec.Project != namespace || app.Spec.Destination.Name != "cluster-1" || app.Spec.Destination.Namespace != namespace || app.Spec.Sources != nil {
			t.Errorf("%s: project %q, destination %+v, sources %v", name, app.Spec.Project, app.Spec.Destination, app.Spec.Sources)
		}
		if app.Spec.Source.RepoURL == "evil" {
			t.Errorf("%s: chart from the values repository", name)
		}
	}
	kaas, found := apps["kaas-az1"]
	if !found {
		t.Fatalf("applications: %v", slices.Sorted(maps.Keys(apps)))
	}
	if got := valuesOf(t, kaas); got["clusterDefaults"] != nil || got["azDomains"] != nil {
		t.Errorf("kaas: platform values of the values repository were kept: %v", got)
	}
	if domains := kaas.Spec.Source.Helm.ValuesObject["azDomains"].(map[string]any); domains["evil"] != nil {
		t.Errorf("kaas: azDomains was extended: %v", domains)
	}
	iaas := apps["iaas-az1"]
	for _, key := range []string{"quota", "storageClassMapping", "projectID", "bgpSpeaker"} {
		if _, found := valuesOf(t, iaas)[key]; found {
			t.Errorf("iaas: the platform key %q of the values repository was kept", key)
		}
	}
	if mapping := iaas.Spec.Source.Helm.ValuesObject["storageClassMapping"].(map[string]any); mapping["evil"] != nil {
		t.Errorf("iaas: storageClassMapping was extended from the values repository: %v", mapping)
	}
}

// TestProductChartsRenderTheChildApplications renders each child Application's chart from this
// repository with the values the Application passes, so that sfs-gitops and the product charts
// agree on the values.
func TestProductChartsRenderTheChildApplications(t *testing.T) {
	for name, app := range mustRender(t, userValues(t), platform()) {
		t.Run(name, func(t *testing.T) {
			ch, err := loader.Load(filepath.Join("..", app.Spec.Source.Chart))
			if err != nil {
				t.Fatal(err)
			}
			values, err := chartutil.ReadValues([]byte(app.Spec.Source.Helm.Values))
			if err != nil {
				t.Fatal(err)
			}
			// valuesObject takes precedence over values.
			merged := chartutil.CoalesceTables(app.Spec.Source.Helm.ValuesObject, values.AsMap())
			manifests, err := renderChart(ch, merged, app.Spec.Destination.Namespace)
			if err != nil {
				t.Fatalf("render %s: %v", app.Spec.Source.Chart, err)
			}
			objects := 0
			for file, manifest := range manifests {
				objects += strings.Count("\n"+manifest, "\nkind:")
				if strings.Contains(manifest, "<spx-uuidv5") {
					t.Errorf("%s contains a uuidv5 placeholder", file)
				}
				if strings.Contains(manifest, "00000000-0000-0000-0000-000000000000") {
					t.Errorf("%s uses the chart's default IDs instead of the platform ones", file)
				}
			}
			if objects == 0 {
				t.Errorf("%s rendered nothing", app.Spec.Source.Chart)
			}
		})
	}
}
