{{/*
An Application deploying resources of a product in an availability zone, with the chart the
platform offers for it.
Arguments:
- root: the chart context
- zone: the availability zone (an entry of .Values.superphenix.availabilityZones)
- product: the product (an entry of .Values.products)
- offer: the product in the zone: chart, versions, enforced values and protected keys
- name: the name of the Application
- values: the values from the values repository
- version: the version of the resource, for a versioned product
- resource: localID, effectiveID and name of the resource, for an Application per resource
*/}}
{{- define "sfs-gitops.application" -}}
{{- $superphenix := .root.Values.superphenix }}

{{- /* The chart of the resource's version, or else the chart of the product. */}}
{{- $chart := .offer.chart }}
{{- with .version }}
{{- with (get ($.offer.versions | default dict) (toString .)).chart }}{{ $chart = . }}{{ end }}
{{- end }}

{{- /* The values the platform sets, which take precedence over the values repository. */}}
{{- $platformValues := mergeOverwrite (deepCopy (.offer.values | default dict)) (dict
    "organizationID" $superphenix.organization.id
    "organizationName" $superphenix.organization.name
    "projectID" $superphenix.project.id
    "projectName" $superphenix.project.name
    "location" .zone.name
    "gitops" true
) }}
{{- with .zone.storageClassMapping }}{{ $_ := set $platformValues "storageClassMapping" . }}{{ end }}
{{- with .zone.deviceMapping }}{{ $_ := set $platformValues "deviceMapping" . }}{{ end }}

{{- /* The values repository loses the keys the platform sets, so that it cannot extend their maps,
       and the product's protected keys. */}}
{{- $userValues := deepCopy .values }}
{{- range concat (keys $platformValues) (.offer.protectedKeys | default list) }}
{{- $_ := unset $userValues . }}
{{- end }}

{{- /* The Application settings of the product, over the defaults. The other fields of the
       Application come from the platform. */}}
{{- $settings := merge
    (pick (.product.application | default dict) "syncPolicy" "ignoreDifferences" "revisionHistoryLimit" "info")
    (pick (.root.Values.application | default dict) "syncPolicy" "ignoreDifferences" "revisionHistoryLimit" "info")
}}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: {{ .name | quote }}
  namespace: {{ $superphenix.namespace | quote }}
  labels:
    {{- include "sfs-gitops.labels" .root | nindent 4 }}
    operator.superphenix.net/managed: "true"
    superphenix.net/gitops: "true"
    superphenix.net/organizationID: {{ printf "spx-%s" $superphenix.organization.id | quote }}
    superphenix.net/projectID: {{ printf "spx-%s" $superphenix.project.id | quote }}
    {{- with .resource }}
    superphenix.net/resourceLocalID: {{ .localID | quote }}
    superphenix.net/resourceEffectiveID: {{ .effectiveID | quote }}
    superphenix.net/resourceName: {{ .name | toString | quote }}
    {{- end }}
  # No resources finalizer, like the Applications the Superphenix API creates: deleting the
  # Application, e.g. when the resource is removed from the values repository and pruned, leaves
  # what it deployed in place. A finalizer is only added to delete the resources on purpose.
spec:
  project: {{ $superphenix.appProject | quote }}
  destination:
    name: {{ .zone.destination | quote }}
    namespace: {{ $superphenix.namespace | quote }}
  source:
    repoURL: {{ $chart.repoURL | quote }}
    {{- with $chart.chart }}
    chart: {{ . | quote }}
    {{- else }}
    path: {{ $chart.path | quote }}
    {{- end }}
    targetRevision: {{ $chart.targetRevision | quote }}
    helm:
      releaseName: {{ .name | quote }}
      values: |
        {{- toYaml $userValues | nindent 8 }}
      valuesObject:
        {{- toYaml $platformValues | nindent 8 }}
  {{- with $settings }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
{{- end }}
