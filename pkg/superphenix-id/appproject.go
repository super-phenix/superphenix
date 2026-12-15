package superphenixId

// The Argo CD AppProject of a project scopes the Applications deploying its resources, created
// through the Superphenix API or GitOps. The API and the operator both create it: they share its
// definition here, so that they never fight over it.

// AppProjectName returns the name of the AppProject of a project, in the Argo CD namespace.
func AppProjectName(projectID string) string {
	return ToSPXID(projectID)
}

// AppProjectSpec returns the spec of the AppProject of a project, as an unstructured object (this
// module does not depend on Argo CD). Its Applications must live in the project namespace and can
// only deploy to that namespace, and to velero-system for the backups, in any cluster.
func AppProjectSpec(projectID string) map[string]any {
	namespace := ToSPXID(projectID)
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

// AppProjectLabels returns the labels of the AppProject of a project.
func AppProjectLabels(orgaID, projectID string) map[string]string {
	m := Metadata{OrgId: orgaID, ProjectId: projectID}
	return m.GetLabels()
}
