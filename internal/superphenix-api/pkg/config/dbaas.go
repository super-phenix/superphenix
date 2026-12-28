package config

import "fmt"

// PostgresVersionConfig is a supported PostgreSQL version with an optional
// chart repo override. When Repo is set it fully replaces the profile repo.
type PostgresVersionConfig struct {
	Version string             `yaml:"version"`
	Repo    *RepoArgoAppConfig `yaml:"repo,omitempty"`
}

// DBaaSVersionProfile is the DBaaS configuration of the AZs selected by its key
// in DBaaSArgoAppConfig.Versions.
type DBaaSVersionProfile struct {
	Repo             RepoArgoAppConfig       `yaml:"repo"`
	PostgresVersions []PostgresVersionConfig `yaml:"postgresVersions"`
}

func (p DBaaSVersionProfile) validate() []string {
	var errs []string
	if p.Repo.RepoURL == "" || p.Repo.TargetRevision == "" {
		errs = append(errs, ".repo must set repoURL and targetRevision")
	}
	if len(p.PostgresVersions) == 0 {
		errs = append(errs, ".postgresVersions must not be empty")
	}
	for _, v := range p.PostgresVersions {
		if v.Repo != nil && (v.Repo.RepoURL == "" || v.Repo.TargetRevision == "") {
			errs = append(errs, fmt.Sprintf(".postgresVersions[%q].repo must set repoURL and targetRevision", v.Version))
		}
	}
	return errs
}

// DBaaSArgoAppConfig is the DBaaS product configuration.
type DBaaSArgoAppConfig struct {
	// Versions holds the DBaaS profiles, keyed by minimum AZ SPX version. Empty
	// means no AZ offers databases.
	Versions VersionedProfiles[DBaaSVersionProfile] `yaml:"versions"`
}

// Chart returns the chart p configures for postgresVersion and whether the
// version is supported. A version's own Repo fully replaces p.Repo.
func (p DBaaSVersionProfile) Chart(postgresVersion string) (RepoArgoAppConfig, bool) {
	for _, v := range p.PostgresVersions {
		if v.Version == postgresVersion {
			if v.Repo != nil {
				return *v.Repo, true
			}
			return p.Repo, true
		}
	}
	return RepoArgoAppConfig{}, false
}
