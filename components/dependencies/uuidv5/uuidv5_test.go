package uuidv5_test

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"sigs.k8s.io/yaml"
)

// The charts compute UUIDv5s in Helm (templates/_uuidv5.tpl) instead of emitting
// <spx-uuidv5 NS NAME> placeholders for this ArgoCD plugin to replace. These tests live with the
// plugin since they check that the charts compute the IDs it computed.
const chartsDir = ".."

var uuidv5Charts = []string{"sfs-gitops", "sfs-kaas", "sfs-baas", "sfs-iaas", "sfs-dbaas-postgresql"}

const uuidv5HelperFile = "templates/_uuidv5.tpl"

// TestUUIDv5HelperIsIdenticalInEveryChart keeps the copies of the helper in sync: they may only
// differ by the chart prefix of the template name.
func TestUUIDv5HelperIsIdenticalInEveryChart(t *testing.T) {
	var reference, referenceChart string
	for _, name := range uuidv5Charts {
		data, err := os.ReadFile(filepath.Join(chartsDir, name, uuidv5HelperFile))
		if err != nil {
			t.Fatal(err)
		}
		normalized := strings.ReplaceAll(string(data), name+".", "CHART.")
		if reference == "" {
			reference, referenceChart = normalized, name
			continue
		}
		if normalized != reference {
			t.Errorf("%s/%s differs from %s/%s: copy it and replace the chart name", name, uuidv5HelperFile, referenceChart, uuidv5HelperFile)
		}
	}
}

// TestUUIDv5HelperMatchesGo compares the helper of every chart with uuid.NewSHA1, the function the
// API uses for the same IDs, and with the examples of the uuidv5 plugin README.
func TestUUIDv5HelperMatchesGo(t *testing.T) {
	type testCase struct {
		NS   string `json:"ns"`
		Name string `json:"name"`
	}
	const randomCases = 300
	names := []string{"", "a b", "a>b", "<spx-uuidv5", "Ünïcödé-名前", strings.Repeat("x", 300), "10.32.0.0/24", "80-10.32.0.10-8080-tcp"}
	cases := make([]testCase, 0, 5+len(names)+randomCases)
	cases = append(cases,
		testCase{NS: "015266f2-a63e-40dd-82e0-7f7c758a63db", Name: "test"},
		testCase{NS: "00000000-0000-0000-0000-000000000000", Name: "x"},
		testCase{NS: "ffffffff-ffff-ffff-ffff-ffffffffffff", Name: "x"},
		testCase{NS: "015266F2-A63E-40DD-82E0-7F7C758A63DB", Name: "uppercase namespace"},
		testCase{NS: "015266f2a63e40dd82e07f7c758a63db", Name: "namespace without dashes"},
	)
	for _, name := range names {
		cases = append(cases, testCase{NS: uuid.NewString(), Name: name})
	}
	random := rand.New(rand.NewSource(1))
	for range randomCases {
		name := make([]byte, random.Intn(64))
		for i := range name {
			name[i] = byte(' ' + random.Intn(95))
		}
		cases = append(cases, testCase{NS: uuid.NewString(), Name: string(name)})
	}

	for _, chartName := range uuidv5Charts {
		t.Run(chartName, func(t *testing.T) {
			ch := helperOnlyChart(t, chartName, fmt.Sprintf(
				`{{- range .Values.cases }}{{ include %q (dict "NS" .ns "NAME" .name) }}{{ "\n" }}{{- end }}`,
				chartName+".getUUIDv5"))
			rendered := renderChart(t, ch, map[string]any{"cases": cases})
			got := strings.Split(strings.TrimSuffix(rendered["test"], "\n"), "\n")
			if len(got) != len(cases) {
				t.Fatalf("rendered %d IDs, want %d", len(got), len(cases))
			}
			for i, c := range cases {
				want := uuid.NewSHA1(uuid.MustParse(c.NS), []byte(c.Name)).String()
				if got[i] != want {
					t.Errorf("uuidv5(%s, %q) = %s, want %s", c.NS, c.Name, got[i], want)
				}
			}
		})
	}

	t.Run("plugin README examples", func(t *testing.T) {
		ch := helperOnlyChart(t, "sfs-iaas", `{{ include "sfs-iaas.getUUIDv5" (dict "NS" "015266f2-a63e-40dd-82e0-7f7c758a63db" "NAME" "test") }}
{{ include "sfs-iaas.getUUIDv5" (dict "NS" "a0e9fcdd-5298-449b-b1f7-05d7afa892c5" "NAME" (include "sfs-iaas.getUUIDv5" (dict "NS" "ae81e70e-7c26-46e9-b5d3-fb6a6dfe6f32" "NAME" "test"))) }}`)
		got := renderChart(t, ch, nil)["test"]
		want := "21a9b557-3d12-563d-933e-e07f3d969ae2\ne33c44cd-7010-549d-90ae-a7c23b4105b5"
		if got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
	})
}

// TestUUIDv5HelperRejectsInvalidNamespaces checks that an invalid namespace fails the render; the
// plugin wrote "<error-NS>" in the manifest instead.
func TestUUIDv5HelperRejectsInvalidNamespaces(t *testing.T) {
	for _, ns := range []string{"", "not-a-uuid", "015266f2-a63e-40dd-82e0-7f7c758a63d", "015266f2-a63e-40dd-82e0-7f7c758a63dbb", "g15266f2-a63e-40dd-82e0-7f7c758a63db"} {
		ch := helperOnlyChart(t, "sfs-iaas", fmt.Sprintf(`{{ include "sfs-iaas.getUUIDv5" (dict "NS" %q "NAME" "x") }}`, ns))
		if _, err := render(ch, nil); err == nil || !strings.Contains(err.Error(), "is not a UUID") {
			t.Errorf("namespace %q: got error %v, want a 'not a UUID' failure", ns, err)
		}
	}
}

// TestChartsRenderTheSameIDsAsThePlugin renders each chart that used the plugin with testdata/<chart>.yaml twice:
// with the Helm helper, and with the former placeholder helper followed by the plugin's
// substitution. Both renders must be identical.
func TestChartsRenderTheSameIDsAsThePlugin(t *testing.T) {
	minObjects := map[string]int{"sfs-gitops": 3, "sfs-kaas": 30, "sfs-baas": 2, "sfs-iaas": 20}
	for chartName, minimum := range minObjects {
		t.Run(chartName, func(t *testing.T) {
			values, err := chartutil.ReadValuesFile(filepath.Join("testdata", chartName+".yaml"))
			if err != nil {
				t.Fatal(err)
			}

			native := renderChart(t, loadChart(t, chartName), values)

			pluginChart := loadChart(t, chartName)
			replaceTemplate(t, pluginChart, uuidv5HelperFile, fmt.Sprintf(
				`{{- define "%s.getUUIDv5" -}}{{- printf "<spx-uuidv5 %%s %%s>" .NS .NAME }}{{- end }}`, chartName))
			plugin := renderChart(t, pluginChart, values)

			objects := 0
			for file, manifest := range native {
				if strings.Contains(manifest, "<spx-uuidv5") {
					t.Errorf("%s still contains a uuidv5 placeholder", file)
				}
				if resolved := resolvePlaceholders(plugin[file]); resolved != manifest {
					t.Errorf("%s differs from the plugin output:\n--- plugin\n%s\n--- helm\n%s", file, resolved, manifest)
				}
				objects += strings.Count("\n"+manifest, "\nkind:")
			}
			if objects < minimum {
				t.Errorf("the fixture rendered %d objects, want at least %d: it no longer exercises the chart", objects, minimum)
			}
		})
	}
}

var placeholder = regexp.MustCompile(`<spx-uuidv5 ([^\s<>]+) ([^\s<>]+)>`)

// resolvePlaceholders replaces the placeholders like the uuidv5 plugin (parser.py) does on
// well-formed input. The regular expression only matches placeholders without nested ones, so
// replacing until none is left resolves the innermost placeholders first.
func resolvePlaceholders(manifest string) string {
	for placeholder.MatchString(manifest) {
		manifest = placeholder.ReplaceAllStringFunc(manifest, func(match string) string {
			parts := placeholder.FindStringSubmatch(match)
			ns, err := uuid.Parse(parts[1])
			if err != nil {
				return "<error-" + parts[1] + ">"
			}
			return uuid.NewSHA1(ns, []byte(parts[2])).String()
		})
	}
	return manifest
}

func loadChart(t *testing.T, name string) *chart.Chart {
	t.Helper()
	ch, err := loader.Load(filepath.Join(chartsDir, name))
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return ch
}

// helperOnlyChart returns the chart with its helpers only, plus a "test" template.
func helperOnlyChart(t *testing.T, name, testTemplate string) *chart.Chart {
	t.Helper()
	ch := loadChart(t, name)
	var templates []*chart.File
	for _, file := range ch.Templates {
		if strings.HasPrefix(filepath.Base(file.Name), "_") {
			templates = append(templates, file)
		}
	}
	ch.Templates = append(templates, &chart.File{Name: "templates/test", Data: []byte(testTemplate)})
	return ch
}

func replaceTemplate(t *testing.T, ch *chart.Chart, name, data string) {
	t.Helper()
	for _, file := range ch.Templates {
		if file.Name == name {
			file.Data = []byte(data)
			return
		}
	}
	t.Fatalf("%s has no %s", ch.Name(), name)
}

// renderChart renders a chart and returns its manifests indexed by template path, relative to the
// chart's templates directory.
func renderChart(t *testing.T, ch *chart.Chart, values map[string]any) map[string]string {
	t.Helper()
	rendered, err := render(ch, values)
	if err != nil {
		t.Fatalf("render %s: %v", ch.Name(), err)
	}
	return rendered
}

func render(ch *chart.Chart, values map[string]any) (map[string]string, error) {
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
		Name: "test", Namespace: "test", Revision: 1, IsInstall: true,
	}, chartutil.DefaultCapabilities)
	if err != nil {
		return nil, err
	}
	rendered, err := engine.Render(ch, renderValues)
	if err != nil {
		return nil, err
	}
	manifests := make(map[string]string, len(rendered))
	for path, manifest := range rendered {
		manifests[strings.TrimPrefix(path, ch.Name()+"/templates/")] = manifest
	}
	return manifests, nil
}
