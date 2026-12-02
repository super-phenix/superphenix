{{/*
Expand the name of the chart.
*/}}
{{- define "sfs-dbaas-postgresql.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "sfs-dbaas-postgresql.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "sfs-dbaas-postgresql.labels" -}}
helm.sh/chart: {{ include "sfs-dbaas-postgresql.chart" . }}
{{ include "sfs-dbaas-postgresql.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.Version | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{ include "sfs-dbaas-postgresql.spxLabels" . }}
{{- end }}

{{/*
SPX labels
*/}}
{{- define "sfs-dbaas-postgresql.spxLabels" -}}
superphenix.net/gitops: {{ .Values.gitops | quote }}
superphenix.net/organizationID: spx-{{ .Values.organizationID }}
superphenix.net/projectID: spx-{{ .Values.projectID }}
{{- if .Values.gitops }}
superphenix.net/organizationName: {{ .Values.organizationName | quote }}
superphenix.net/projectName: {{ .Values.projectName | quote }}
{{- end }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "sfs-dbaas-postgresql.selectorLabels" -}}
app.kubernetes.io/name: {{ include "sfs-dbaas-postgresql.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Returns the SPX effective ID of a resource
*/}}
{{- define "sfs-dbaas-postgresql.spxEID" -}}
{{- printf "spx-%s" (include "sfs-dbaas-postgresql.getUUIDv5" (dict "NS" .project "NAME" .localID)) }}
{{- end }}

{{/*
Generate UUIDv5 through external templating
*/}}
{{- define "sfs-dbaas-postgresql.getUUIDv5" -}}
{{- printf "<spx-uuidv5 %s %s>" .NS .NAME }}
{{- end }}

{{/*
CloudNative-PG services exposed for a database, comma-separated: rw, ro with more than one
instance, and r
*/}}
{{- define "sfs-dbaas-postgresql.roles" -}}
{{- $roles := list "rw" }}
{{- if gt (int (.instances | default 1)) 1 }}
{{- $roles = append $roles "ro" }}
{{- end }}
{{- $roles = append $roles "r" }}
{{- join "," $roles }}
{{- end }}

{{/*
Memory of an instance in MiB, from a Mi, Gi or Ti quantity
*/}}
{{- define "sfs-dbaas-postgresql.memoryMi" -}}
{{- $memory := toString . }}
{{- $factors := dict "Mi" 1 "Gi" 1024 "Ti" 1048576 }}
{{- if not (regexMatch "^[0-9]+(\\.[0-9]+)?(Mi|Gi|Ti)$" $memory) }}
{{- fail (printf "Database memory %s must be a quantity in Mi, Gi or Ti" $memory) }}
{{- end }}
{{- $unit := regexFind "(Mi|Gi|Ti)$" $memory }}
{{- $mi := mulf (trimSuffix $unit $memory | float64) (get $factors $unit) | floor | int }}
{{- if lt $mi 4 }}
{{- fail (printf "Database memory %s must be at least 4Mi" $memory) }}
{{- end }}
{{- $mi }}
{{- end }}

{{/*
HAProxy configuration forwarding each proxy port to its CloudNative-PG service
*/}}
{{- define "sfs-dbaas-postgresql.proxyConfig" -}}
{{- $ := .root }}
{{- $dbID := .dbID }}
{{- $defaults := $.Values.databaseDefaults -}}
global
  log stdout format raw local0
  # Resolve IPv6 addresses only
  dns-accept-family ipv6
  # Unset, HAProxy derives it from the fd limit and preallocates for it
  maxconn {{ mul (int .maxConnections) (len .roles) }}
defaults
  mode tcp
  log global
  timeout connect 5s
  timeout client 1h
  timeout server 1h
resolvers k8s
  nameserver dns {{ $defaults.proxy.dnsServer }}:53
  hold valid 10s
{{- range $role := .roles }}
frontend fe_{{ $role }}
  bind :{{ get $defaults.proxy.ports $role }}
  default_backend be_{{ $role }}
backend be_{{ $role }}
  server {{ $role }} {{ printf "postgres-%s-%s.%s.svc.%s" $role $dbID $.Release.Namespace $defaults.clusterDomain }}:{{ $defaults.port }} resolvers k8s init-addr none check
{{- end }}
{{- end }}
