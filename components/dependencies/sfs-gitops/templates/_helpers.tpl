{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "sfs-gitops.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "sfs-gitops.labels" -}}
helm.sh/chart: {{ include "sfs-gitops.chart" . }}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Returns the SPX effective ID of a resource
*/}}
{{- define "sfs-gitops.spxEID" -}}
{{- printf "spx-%s" (include "sfs-gitops.getUUIDv5" (dict "NS" .project "NAME" .localID)) }}
{{- end }}

{{/*
Products this chart deploys, keyed by their key in the values. Being a template, the registry cannot
be changed from the values repository. For each product:
- prefix: prefix of its Application names
- scope: "resource" deploys one Application per resource, with the resource under valuesKey;
  "availabilityZone" deploys one Application per availability zone, with the whole product values
- protectedKeys: top-level keys of the product values that only the platform sets, removed from the
  user values ("availabilityZone" scope only: in the "resource" scope, users only set valuesKey)
- ignoreDifferences: added to its Applications
The platform values (spx) give, per availability zone, the chart and the enforced values of each
product available there.
*/}}
{{- define "sfs-gitops.products" -}}
kubernetes:
  prefix: kaas
  scope: resource
  valuesKey: clusters
  ignoreDifferences:
    {{- range list "batch/Job" "infrastructure.cluster.x-k8s.io/KubevirtMachineTemplate" }}
    - group: {{ dir . }}
      kind: {{ base . }}
      jsonPointers:
        - /metadata/labels/app.kubernetes.io~1version
        - /metadata/labels/helm.sh~1chart
        - /metadata/labels/superphenix.net~1gitops
        - /spec
    {{- end }}
backups:
  prefix: baas
  scope: resource
  valuesKey: backups
iaas:
  prefix: iaas
  scope: availabilityZone
  protectedKeys: [bgpSpeaker, mtu, mtuAutodetection, quota, global]
{{- end }}

{{/*
Values every product chart receives from the platform and users cannot set.
*/}}
{{- define "sfs-gitops.identityKeys" -}}
{{- list "organizationID" "organizationName" "projectID" "projectName" "location" "gitops" "storageClassMapping" "deviceMapping" | toJson }}
{{- end }}

{{/*
Decodes the platform values set by the operator in .Values.spx.
*/}}
{{- define "sfs-gitops.platform" -}}
{{- if not .Values.spx }}
{{- fail "spx is not set: the platform values are set by the Superphenix operator" }}
{{- end }}
{{- $platform := .Values.spx | b64dec | fromJson }}
{{- if hasKey $platform "Error" }}
{{- fail (printf "spx is not a base64-encoded JSON object: %s" $platform.Error) }}
{{- end }}
{{- range $key := list "organization" "project" "namespace" "appProject" "availabilityZones" }}
{{- if not (hasKey $platform $key) }}
{{- fail (printf "spx has no %q" $key) }}
{{- end }}
{{- end }}
{{- $platform | toJson }}
{{- end }}

{{/*
Selects the chart deploying a resource of a product in an availability zone. A product listing
kubeVersions (Kubernetes) uses the chart of the resource's kubeVersion, or the product chart when
that version sets none, and rejects the versions it does not list.
Arguments: product (the platform values of the product in the zone), item, productKey, localID, zone.
*/}}
{{- define "sfs-gitops.selectChart" -}}
{{- $chart := .product.chart }}
{{- with .product.kubeVersions }}
{{- $version := toString ($.item.kubeVersion | default "") }}
{{- if not (hasKey . $version) }}
{{- fail (printf "%s.%s: kubeVersion %q is not available in %s (available: %s)" $.productKey $.localID $version $.zone (keys . | sortAlpha | join ", ")) }}
{{- end }}
{{- with (get . $version).chart }}
{{- $chart = . }}
{{- end }}
{{- end }}
{{- if not (and $chart $chart.repoURL $chart.targetRevision) }}
{{- fail (printf "%s.%s: no chart is configured for this product in %s" .productKey .localID .zone) }}
{{- end }}
{{- $chart | toJson }}
{{- end }}

{{/*
Renders a child Application.
Arguments: root, platform, zone (an entry of platform.availabilityZones), product (registry entry),
productKey, name, chart, values (user values), enforced (platform values of the product in the zone),
and for a resource: localID, effectiveID, resourceName.
*/}}
{{- define "sfs-gitops.application" -}}
{{- $projectID := .platform.project.id }}
{{- $enforced := dict
    "organizationID" .platform.organization.id
    "organizationName" .platform.organization.name
    "projectID" $projectID
    "projectName" .platform.project.name
    "location" .zone.name
    "gitops" true
}}
{{- with .zone.storageClassMapping }}{{ $_ := set $enforced "storageClassMapping" . }}{{ end }}
{{- with .zone.deviceMapping }}{{ $_ := set $enforced "deviceMapping" . }}{{ end }}
{{- $enforced = mergeOverwrite (deepCopy (.enforced | default dict)) $enforced }}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: {{ .name | quote }}
  namespace: {{ .root.Release.Namespace | quote }}
  labels:
    {{- include "sfs-gitops.labels" .root | nindent 4 }}
    operator.superphenix.net/managed: "true"
    superphenix.net/gitops: "true"
    superphenix.net/organizationID: {{ printf "spx-%s" .platform.organization.id | quote }}
    superphenix.net/projectID: {{ printf "spx-%s" $projectID | quote }}
    {{- if .localID }}
    superphenix.net/resourceLocalID: {{ .localID | quote }}
    superphenix.net/resourceEffectiveID: {{ .effectiveID | quote }}
    superphenix.net/resourceName: {{ .resourceName | quote }}
    {{- end }}
  finalizers:
    # Deleting the Application, e.g. when the resource is removed from the values repository,
    # deletes what it deployed.
    - resources-finalizer.argocd.argoproj.io
spec:
  project: {{ .platform.appProject | quote }}
  destination:
    name: {{ .zone.destination | quote }}
    namespace: {{ .platform.namespace | quote }}
  source:
    repoURL: {{ .chart.repoURL | quote }}
    targetRevision: {{ .chart.targetRevision | quote }}
    {{- with .chart.chart }}
    chart: {{ . | quote }}
    {{- end }}
    {{- with .chart.path }}
    path: {{ . | quote }}
    {{- end }}
    helm:
      releaseName: {{ .name | quote }}
      # Values from the values repository.
      values: |
        {{- .values | toYaml | nindent 8 }}
      # Values from the platform: they take precedence over the values above.
      valuesObject:
        {{- $enforced | toYaml | nindent 8 }}
  {{- with .product.ignoreDifferences }}
  ignoreDifferences:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  syncPolicy:
    automated:
      prune: true
      selfHeal: true
    syncOptions:
      - ApplyOutOfSyncOnly=true
      - RespectIgnoreDifferences=true
      - CreateNamespace=false
{{- end }}
