package superphenixId

import "testing"

func TestAppProject(t *testing.T) {
	const projectID = "0e7f6a1c-3d2b-4f6e-8b9a-1c2d3e4f5a6b"
	if got := AppProjectName(projectID); got != "spx-"+projectID {
		t.Errorf("AppProjectName = %q", got)
	}
	spec := AppProjectSpec(projectID)
	if got := spec["sourceNamespaces"].([]any)[0]; got != "spx-"+projectID {
		t.Errorf("sourceNamespaces = %v", spec["sourceNamespaces"])
	}
	destinations := spec["destinations"].([]any)
	if len(destinations) != 2 || destinations[0].(map[string]any)["namespace"] != "spx-"+projectID {
		t.Errorf("destinations = %v", destinations)
	}
	labels := AppProjectLabels("5b0c7c43-6a1e-4c8f-9a39-2f2f3b9e1a10", projectID)
	if labels[SpxLabelProjectID] == "" || labels[SpxLabelOrganizationID] == "" {
		t.Errorf("labels = %v", labels)
	}
}
