package config

import (
	"bytes"
	"testing"
)

func TestDBaaSVersionsDecode(t *testing.T) {
	const yaml = `productsConfig:
  argoApp:
    dbaas:
      versions:
        "0.12.0":
          repo: {repoURL: ghcr.io/super-phenix/charts, chart: sfs-dbaas-postgresql, targetRevision: "0.12.0"}
          postgresVersions:
            - version: "18.4"
            - version: "17.11"
              repo: {repoURL: ghcr.io/super-phenix/charts, chart: sfs-dbaas-postgresql, targetRevision: "0.11.0"}
        "0.11.0":
          repo: {repoURL: ghcr.io/super-phenix/charts, chart: sfs-dbaas-postgresql, targetRevision: "0.11.0"}
          postgresVersions:
            - version: "17.11"
`
	v := newViper()
	if err := v.ReadConfig(bytes.NewBufferString(yaml)); err != nil {
		t.Fatalf("ReadConfig() error = %v", err)
	}
	var c Config
	if err := v.Unmarshal(&c); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	versions := c.ProductsConfig.ArgoApp.DBaaS.Versions
	if len(versions) != 2 {
		t.Fatalf("Versions = %+v, want the 0.12.0 and 0.11.0 keys", versions)
	}

	tests := []struct {
		name            string
		profile         string
		postgresVersion string
		wantRevision    string
		wantOk          bool
	}{
		{name: "profile repo", profile: "0.12.0", postgresVersion: "18.4", wantRevision: "0.12.0", wantOk: true},
		{name: "version repo", profile: "0.12.0", postgresVersion: "17.11", wantRevision: "0.11.0", wantOk: true},
		{name: "version of another profile", profile: "0.11.0", postgresVersion: "18.4"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chart, ok := versions[tt.profile].Chart(tt.postgresVersion)
			if ok != tt.wantOk || chart.TargetRevision != tt.wantRevision {
				t.Errorf("Chart(%q) = %+v, %v, want revision %q, %v", tt.postgresVersion, chart, ok, tt.wantRevision, tt.wantOk)
			}
		})
	}
}
