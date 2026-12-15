{{/*
Labels of every object of the chart.
*/}}
{{- define "sfs-gitops.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Effective ID of a resource, as the Superphenix API computes it: "spx-" and the UUIDv5 of its local
ID in the namespace of its project ID.
Arguments: projectID, localID.
*/}}
{{- define "sfs-gitops.effectiveID" -}}
{{- printf "spx-%s" (include "sfs-gitops.getUUIDv5" (dict "NS" .projectID "NAME" .localID)) }}
{{- end }}
