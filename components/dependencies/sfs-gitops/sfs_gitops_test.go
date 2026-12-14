package sfsgitops_test

import (
	"encoding/base64"
	"encoding/json"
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
				"name":                "az1",
				"destination":         "cluster-1",
				"storageClassMapping": map[string]any{"default": "ceph-rbd", "standard": "ceph-rbd"},
				"products": map[string]any{
					"kubernetes": map[string]any{
						"chart": chartRef("sfs-kaas", "0.12.0"),
						"kubeVersions": map[string]any{
							"v1.35.5": map[string]any{},
							"v1.34.0": map[string]any{"chart": chartRef("sfs-kaas", "1.0.15")},
						},
						"values": map[string]any{
							"azCount":         1,
							"azDomains":       map[string]any{"az1": map[string]any{"internal": "az1.internal", "external": "%s.az1"}},
							"defaultImageUrl": "oci://example/talos",
						},
					},
					"backups": map[string]any{"chart": chartRef("sfs-baas", "0.2.2")},
					"iaas":    map[string]any{"chart": chartRef("sfs-iaas", "1.4.2")},
				},
			},
			map[string]any{"name": "az2", "destination": "cluster-2", "products": map[string]any{}},
		},
	}
}

func encode(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(data)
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
		IgnoreDifferences []any `json:"ignoreDifferences"`
	} `json:"spec"`
}

// render renders sfs-gitops like Argo CD does: the values repository files, then the platform
// values as a parameter, which takes precedence.
func render(values map[string]any, spx string) (map[string]application, error) {
	ch, err := loader.Load(".")
	if err != nil {
		return nil, err
	}
	merged := chartutil.CoalesceTables(map[string]any{"spx": spx}, values)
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

func mustRender(t *testing.T, values map[string]any, spx string) map[string]application {
	t.Helper()
	apps, err := render(values, spx)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return apps
}

func effectiveID(localID string) string {
	return "spx-" + uuid.NewSHA1(uuid.MustParse(projectID), []byte(localID)).String()
}

func TestApplications(t *testing.T) {
	apps := mustRender(t, userValues(t), encode(t, platform()))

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
		if !slices.Contains(app.Metadata.Finalizers, "resources-finalizer.argocd.argoproj.io") {
			t.Errorf("%s: no resources finalizer", name)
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

	var iaasValues map[string]any
	if err := yaml.Unmarshal([]byte(apps["iaas-az1"].Spec.Source.Helm.Values), &iaasValues); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"quota", "storageClassMapping", "projectID", "bgpSpeaker"} {
		if _, found := iaasValues[key]; found {
			t.Errorf("iaas: the platform key %q of the values repository was kept", key)
		}
	}
	if mapping := apps["iaas-az1"].Spec.Source.Helm.ValuesObject["storageClassMapping"].(map[string]any); mapping["evil"] != nil {
		t.Errorf("iaas: storageClassMapping was extended from the values repository: %v", mapping)
	}
}

func TestNothingToDeploy(t *testing.T) {
	apps, err := render(map[string]any{}, "")
	if err != nil || len(apps) != 0 {
		t.Errorf("without platform values nor resources: %d applications, error %v", len(apps), err)
	}
}

func TestKubeVersionSelectsTheChart(t *testing.T) {
	values := map[string]any{"kubernetes": map[string]any{"old": map[string]any{"location": "az1", "kubeVersion": "v1.34.0"}}}
	apps := mustRender(t, values, encode(t, platform()))
	if got := apps["kaas-"+effectiveID("old")].Spec.Source.TargetRevision; got != "1.0.15" {
		t.Errorf("targetRevision = %q, want the chart of v1.34.0", got)
	}
}

func TestRejectedValues(t *testing.T) {
	spx := encode(t, platform())
	cluster := func(fields map[string]any) map[string]any {
		item := map[string]any{"location": "az1", "kubeVersion": "v1.35.5"}
		maps.Copy(item, fields)
		return item
	}
	for name, tc := range map[string]struct {
		values map[string]any
		spx    string
		want   string
	}{
		"unknown product":         {map[string]any{"postgres": map[string]any{}}, spx, `"postgres" is not a product`},
		"unknown location":        {map[string]any{"kubernetes": map[string]any{"k": cluster(map[string]any{"location": "az9"})}}, spx, `location "az9" is not an availability zone`},
		"no location":             {map[string]any{"backups": map[string]any{"b": map[string]any{"type": "VM"}}}, spx, `location "" is not an availability zone`},
		"product not in the zone": {map[string]any{"kubernetes": map[string]any{"k": cluster(map[string]any{"location": "az2"})}}, spx, "kubernetes is not available in az2"},
		"unknown kubeVersion":     {map[string]any{"kubernetes": map[string]any{"k": cluster(map[string]any{"kubeVersion": "v1.99.0"})}}, spx, `kubeVersion "v1.99.0" is not available in az1`},
		"invalid local ID":        {map[string]any{"kubernetes": map[string]any{"My_Cluster": cluster(nil)}}, spx, "must be a lowercase RFC 1123 label"},
		"UUID local ID":           {map[string]any{"kubernetes": map[string]any{uuid.NewString(): cluster(nil)}}, spx, "UUIDs are reserved"},
		"resource not a map":      {map[string]any{"backups": map[string]any{"b": "x"}}, spx, "backups.b must be a map"},
		"no platform values":      {map[string]any{"backups": map[string]any{"b": map[string]any{"location": "az1"}}}, "", "spx is not set"},
		"invalid platform values": {map[string]any{}, "not base64", "spx is not a base64-encoded JSON object"},
		"incomplete platform":     {map[string]any{}, encode(t, map[string]any{"organization": map[string]any{}}), `spx has no "project"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := render(tc.values, tc.spx)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestPlatformValuesCannotBeChangedByTheValuesRepository checks that platform values written in the
// values repository are replaced by the ones the operator sets.
func TestPlatformValuesCannotBeChangedByTheValuesRepository(t *testing.T) {
	values := userValues(t)
	values["spx"] = map[string]any{"appProject": "default", "availabilityZones": []any{}}
	apps := mustRender(t, values, encode(t, platform()))
	if got := apps["iaas-az1"].Spec.Project; got != namespace {
		t.Errorf("project = %q, want %q", got, namespace)
	}
}

// TestProductChartsRenderTheChildApplications renders each child Application's chart from this
// repository with the values the Application passes, so that sfs-gitops and the product charts
// agree on the values.
func TestProductChartsRenderTheChildApplications(t *testing.T) {
	for name, app := range mustRender(t, userValues(t), encode(t, platform())) {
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
