// Package appproject defines the Argo CD AppProject of a Superphenix project, which scopes the
// Applications deploying its resources, created through the Superphenix API or GitOps. The API and
// the operator both create it: they share its definition here, so that they never fight over it.
package appproject

import spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

// Name returns the name of the AppProject of a project, in the Argo CD namespace.
func Name(projectID string) string {
	return spxId.ToSPXID(projectID)
}

// Spec returns the spec of the AppProject of a project, as an unstructured object (this module does
// not depend on Argo CD). Its Applications must live in the project namespace and can only deploy to
// that namespace, and to velero-system for the backups, in any cluster.
func Spec(projectID string) map[string]any {
	namespace := spxId.ToSPXID(projectID)
	return map[string]any{
		"description":              "Project to deploy Superphénix resources in project " + namespace,
		"sourceNamespaces":         []any{namespace},
		"sourceRepos":              []any{"*"},
		"clusterResourceWhitelist": []any{map[string]any{"group": "*", "kind": "*"}},
		"destinations": []any{
			map[string]any{"name": "*", "namespace": namespace},
			map[string]any{"name": "*", "namespace": "velero-system"},
		},
	}
}

// Labels returns the labels of the AppProject of a project.
func Labels(orgaID, projectID string) map[string]string {
	m := spxId.Metadata{OrgId: orgaID, ProjectId: projectID}
	return m.GetLabels()
}
