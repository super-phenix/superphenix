package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	// A configuration that passes every rule; individual sub-tests mutate one
	// field at a time to exercise each rejection path.
	good := func() Config {
		var c Config
		c.DefaultCloudInit = "#cloud-config"
		c.Authentication.JwtIssuer = "superphenix-api"
		c.Authentication.JwtSecret = strings.Repeat("x", 32)
		c.Session.Cors.AllowedOrigins = []string{"https://app.example.com"}
		c.AuditLog.Enabled = true
		c.AuditLog.Retention.DefaultDays = 90
		c.AuditLog.Retention.MinDays = 1
		c.AuditLog.Retention.MaxDays = 365
		c.AuditLog.Retention.UserDays = 90
		c.AuditLog.GarbageCollection.Enabled = true
		c.AuditLog.GarbageCollection.Interval = time.Hour
		c.AuditLog.GarbageCollection.Timeout = 10 * time.Minute
		c.AuditLog.GarbageCollection.BatchSize = 5000
		c.Operator.Namespace = "superphenix-system"
		c.ProductsConfig.ArgoApp.Kubernetes.Versions = VersionedProfiles[KaasVersionProfile]{
			"0.0.0": {Repo: testRepo("0.3.8"), KubeVersions: []KubeVersionConfig{{Version: "v1.34.8"}}},
		}
		return c
	}
	withVersions := func(versions VersionedProfiles[KaasVersionProfile]) func(*Config) {
		return func(c *Config) { c.ProductsConfig.ArgoApp.Kubernetes.Versions = versions }
	}
	withDBaaSVersions := func(versions VersionedProfiles[DBaaSVersionProfile]) func(*Config) {
		return func(c *Config) { c.ProductsConfig.ArgoApp.DBaaS.Versions = versions }
	}
	validDBaaSProfile := DBaaSVersionProfile{Repo: testRepo("0.11.0"), PostgresVersions: []PostgresVersionConfig{{Version: "18.4"}}}
	dbaasOverride := func(repo RepoArgoAppConfig) VersionedProfiles[DBaaSVersionProfile] {
		return VersionedProfiles[DBaaSVersionProfile]{
			"0.11.0": {Repo: testRepo("0.11.0"), PostgresVersions: []PostgresVersionConfig{{Version: "18.4", Repo: &repo}}},
		}
	}
	validProfile := KaasVersionProfile{Repo: testRepo("0.8.0"), KubeVersions: []KubeVersionConfig{{Version: "v1.37.0"}}}

	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{name: "valid config", mutate: func(c *Config) {}, wantErr: ""},
		{name: "empty default cloud-init", mutate: func(c *Config) { c.DefaultCloudInit = "" }, wantErr: "defaultCloudInit must not be empty"},
		{name: "empty jwt secret", mutate: func(c *Config) { c.Authentication.JwtSecret = "" }, wantErr: "jwtSecret must not be empty"},
		{name: "default jwt secret", mutate: func(c *Config) { c.Authentication.JwtSecret = "secret" }, wantErr: `must not be the built-in default "secret"`},
		{name: "short jwt secret", mutate: func(c *Config) { c.Authentication.JwtSecret = "too-short" }, wantErr: "at least 32 bytes"},
		{name: "empty issuer", mutate: func(c *Config) { c.Authentication.JwtIssuer = "" }, wantErr: "jwtIssuer must not be empty"},
		{name: "wildcard origin without opt-in", mutate: func(c *Config) { c.Session.Cors.AllowedOrigins = []string{"https://app.example.com", "*"} }, wantErr: `set session.cors.allowUnsafeWildcard=true`},
		{name: "wildcard origin with opt-in accepted", mutate: func(c *Config) {
			c.Session.Cors.AllowedOrigins = []string{"https://app.example.com", "*"}
			c.Session.Cors.AllowUnsafeWildcard = true
		}, wantErr: ""},
		{name: "audit log disabled skips its rules", mutate: func(c *Config) { c.AuditLog = AuditLogConfig{} }, wantErr: ""},
		{name: "audit retention min below one", mutate: func(c *Config) { c.AuditLog.Retention.MinDays = 0 }, wantErr: "minDays <= defaultDays <= maxDays"},
		{name: "audit retention default above max", mutate: func(c *Config) { c.AuditLog.Retention.DefaultDays = 400 }, wantErr: "minDays <= defaultDays <= maxDays"},
		{name: "audit user retention below one", mutate: func(c *Config) { c.AuditLog.Retention.UserDays = 0 }, wantErr: "userDays must be at least 1"},
		{name: "audit gc without interval", mutate: func(c *Config) { c.AuditLog.GarbageCollection.Interval = 0 }, wantErr: "interval and timeout must be positive"},
		{name: "audit gc batch too large", mutate: func(c *Config) { c.AuditLog.GarbageCollection.BatchSize = 50001 }, wantErr: "batchSize must be between"},
		{name: "audit gc disabled skips its rules", mutate: func(c *Config) {
			c.AuditLog.GarbageCollection.Enabled = false
			c.AuditLog.GarbageCollection.BatchSize = 0
		}, wantErr: ""},
		{name: "empty operator namespace", mutate: func(c *Config) { c.Operator.Namespace = "" }, wantErr: "operator.namespace must not be empty"},
		{name: "no kaas versions", mutate: withVersions(nil), wantErr: "kubernetes.versions must not be empty"},
		{name: "kaas version key not semver", mutate: withVersions(VersionedProfiles[KaasVersionProfile]{"latest": validProfile}), wantErr: `versions["latest"]: key must be a semantic version`},
		{name: "kaas version keys normalised to the same version", mutate: withVersions(VersionedProfiles[KaasVersionProfile]{"0.8.0": validProfile, "v0.8.0": validProfile}), wantErr: "same version as"},
		{name: "kaas profile without repo", mutate: withVersions(VersionedProfiles[KaasVersionProfile]{"0.8.0": {KubeVersions: validProfile.KubeVersions}}), wantErr: `versions["0.8.0"].repo must set repoURL and targetRevision`},
		{name: "kaas profile without kube versions", mutate: withVersions(VersionedProfiles[KaasVersionProfile]{"0.8.0": {Repo: validProfile.Repo}}), wantErr: `versions["0.8.0"].kubeVersions must not be empty`},
		{name: "several kaas profiles", mutate: withVersions(VersionedProfiles[KaasVersionProfile]{"0.0.0": validProfile, "0.7.0": validProfile, "0.8.0": validProfile}), wantErr: ""},
		{name: "no dbaas versions", mutate: withDBaaSVersions(nil), wantErr: ""},
		{name: "valid dbaas profile", mutate: withDBaaSVersions(VersionedProfiles[DBaaSVersionProfile]{"0.11.0": validDBaaSProfile}), wantErr: ""},
		{name: "dbaas version key not semver", mutate: withDBaaSVersions(VersionedProfiles[DBaaSVersionProfile]{"latest": validDBaaSProfile}), wantErr: `dbaas.versions["latest"]: key must be a semantic version`},
		{name: "dbaas profile without repo", mutate: withDBaaSVersions(VersionedProfiles[DBaaSVersionProfile]{"0.11.0": {PostgresVersions: validDBaaSProfile.PostgresVersions}}), wantErr: `dbaas.versions["0.11.0"].repo must set repoURL and targetRevision`},
		{name: "dbaas profile without postgres versions", mutate: withDBaaSVersions(VersionedProfiles[DBaaSVersionProfile]{"0.11.0": {Repo: validDBaaSProfile.Repo}}), wantErr: `dbaas.versions["0.11.0"].postgresVersions must not be empty`},
		{name: "dbaas version with its own repo", mutate: withDBaaSVersions(dbaasOverride(testRepo("0.12.0"))), wantErr: ""},
		{name: "dbaas version repo without url", mutate: withDBaaSVersions(dbaasOverride(RepoArgoAppConfig{TargetRevision: "0.12.0"})), wantErr: `dbaas.versions["0.11.0"].postgresVersions["18.4"].repo must set repoURL and targetRevision`},
		{name: "dbaas version repo without revision", mutate: withDBaaSVersions(dbaasOverride(RepoArgoAppConfig{RepoURL: "ghcr.io/super-phenix/charts"})), wantErr: `dbaas.versions["0.11.0"].postgresVersions["18.4"].repo must set repoURL and targetRevision`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := good()
			tt.mutate(&c)
			err := c.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() returned unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() returned nil, want error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() error = %q, want to contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestPopulateAZs(t *testing.T) {
	tests := []struct {
		name          string
		azCloudInit   string
		wantCloudInit string
	}{
		{name: "inherits the global default", azCloudInit: "", wantCloudInit: "global"},
		{name: "keeps its own default", azCloudInit: "own", wantCloudInit: "own"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := Global
			t.Cleanup(func() { Global = original })
			Global = Config{
				DefaultCloudInit: "global",
				AZs:              map[string]AZConfig{"az1": {DefaultCloudInit: tt.azCloudInit}},
			}

			populateAZs()

			if got := Global.AZs["az1"]; got.Code != "az1" || got.DefaultCloudInit != tt.wantCloudInit {
				t.Fatalf("got %+v, want code az1 and cloud-init %q", got, tt.wantCloudInit)
			}
		})
	}
}

// A config file that omits defaultCloudInit must keep the built-in value, or
// Validate would refuse to start on upgrade.
func TestLoadConfigDefaultCloudInit(t *testing.T) {
	base := `
authentication:
  jwtIssuer: superphenix-api
  jwtSecret: 0123456789abcdef0123456789abcdef
operator:
  namespace: superphenix-system
productsConfig:
  argoApp:
    kubernetes:
      versions:
        "0.0.0":
          repo: {repoURL: ghcr.io/super-phenix/charts, chart: sfs-kaas, targetRevision: "0.6.3"}
          kubeVersions:
            - version: v1.36.3
azs:
  az1:
    name: AZ 1
  az2:
    name: AZ 2
    defaultCloudInit: "#az2"
`
	tests := []struct {
		name       string
		config     string
		wantGlobal string
	}{
		{name: "built-in value when omitted", config: base},
		{name: "user value when set", config: base + "defaultCloudInit: \"#global\"\n", wantGlobal: "#global"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := Global
			t.Cleanup(func() { Global = original })
			Global = Config{}

			t.Chdir(t.TempDir())
			if err := os.WriteFile("config.yaml", []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := LoadConfig(); err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}

			if tt.wantGlobal == "" && !strings.HasPrefix(Global.DefaultCloudInit, "#cloud-config\n") {
				t.Fatalf("unexpected built-in default cloud-init: %q", Global.DefaultCloudInit)
			}
			if tt.wantGlobal != "" && Global.DefaultCloudInit != tt.wantGlobal {
				t.Fatalf("global default = %q, want %q", Global.DefaultCloudInit, tt.wantGlobal)
			}
			if got := Global.AZs["az1"].DefaultCloudInit; got != Global.DefaultCloudInit {
				t.Fatalf("az1 default = %q, want the global one", got)
			}
			if got := Global.AZs["az2"].DefaultCloudInit; got != "#az2" {
				t.Fatalf("az2 default = %q, want its own", got)
			}
		})
	}
}

func testRepo(revision string) RepoArgoAppConfig {
	return RepoArgoAppConfig{RepoURL: "ghcr.io/super-phenix/charts", Chart: "sfs-kaas", TargetRevision: revision}
}

func TestVersionedProfilesFor(t *testing.T) {
	const (
		latest   = "0.8.0 profile"
		previous = "0.7.0 profile"
		catchAll = "catch-all profile"
	)
	withCatchAll := VersionedProfiles[string]{
		"0.8.0": latest,
		"0.0.0": catchAll,
		"0.7.0": previous,
	}
	withoutCatchAll := VersionedProfiles[string]{
		"0.7.0": previous,
		"0.8.0": latest,
	}

	tests := []struct {
		name       string
		profiles   VersionedProfiles[string]
		spxVersion string
		want       string
		wantErr    error
	}{
		{name: "patch above a profile", profiles: withCatchAll, spxVersion: "0.7.5", want: previous},
		{name: "exact profile version", profiles: withCatchAll, spxVersion: "0.8.0", want: latest},
		{name: "patch above the latest profile", profiles: withCatchAll, spxVersion: "0.8.7", want: latest},
		{name: "minor above the latest profile", profiles: withCatchAll, spxVersion: "0.9.3", want: latest},
		{name: "catch-all profile for old AZs", profiles: withCatchAll, spxVersion: "0.3.8", want: catchAll},
		{name: "pre-release of a profile version", profiles: withCatchAll, spxVersion: "0.8.0-rc.1", want: latest},
		{name: "leading v", profiles: withCatchAll, spxVersion: "v0.8.1", want: latest},
		{name: "below every profile", profiles: withoutCatchAll, spxVersion: "0.6.9", wantErr: ErrNoVersionProfile},
		{name: "no profiles", profiles: nil, spxVersion: "0.8.0", wantErr: ErrNoVersionProfile},
		{name: "branch name", profiles: withCatchAll, spxVersion: "main", wantErr: errInvalidSPXVersion},
		{name: "wildcard revision", profiles: withCatchAll, spxVersion: "0.8.*", wantErr: errInvalidSPXVersion},
		{name: "empty version", profiles: withCatchAll, spxVersion: "", wantErr: errInvalidSPXVersion},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.profiles.For(tt.spxVersion)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("For(%q) error = %v, want %v", tt.spxVersion, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("For(%q) unexpected error: %v", tt.spxVersion, err)
			}
			if got != tt.want {
				t.Errorf("For(%q) = %q, want %q", tt.spxVersion, got, tt.want)
			}
		})
	}
}

func TestLoadExtra(t *testing.T) {
	const defaults = "edition:\n  identityProvider:\n    adminUrl: \"http://default\"\n"
	tests := []struct {
		name string
		file string
		env  string
		want string
	}{
		{name: "default without config file", want: "http://default"},
		{name: "default when the file omits the key", file: "logging:\n  pretty: true\n", want: "http://default"},
		{name: "file", file: "edition:\n  identityProvider:\n    adminUrl: http://file\n", want: "http://file"},
		{name: "env wins over the file", file: "edition:\n  identityProvider:\n    adminUrl: http://file\n", env: "http://env", want: "http://env"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tt.file != "" {
				if err := os.WriteFile("config.yaml", []byte(tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.env != "" {
				t.Setenv("SUPERPHENIX-API_EDITION_IDENTITYPROVIDER_ADMINURL", tt.env)
			}
			var out struct {
				Edition struct{ IdentityProvider struct{ AdminURL string } }
			}
			if err := LoadExtra([]byte(defaults), &out); err != nil {
				t.Fatalf("LoadExtra: %v", err)
			}
			if got := out.Edition.IdentityProvider.AdminURL; got != tt.want {
				t.Errorf("adminUrl = %q, want %q", got, tt.want)
			}
		})
	}
}
