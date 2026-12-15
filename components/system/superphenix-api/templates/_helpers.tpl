{{/*
Expand the name of the chart.
*/}}
{{- define "superphenix-api.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "superphenix-api.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "superphenix-api.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "superphenix-api.labels" -}}
helm.sh/chart: {{ include "superphenix-api.chart" . }}
{{ include "superphenix-api.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "superphenix-api.selectorLabels" -}}
app.kubernetes.io/name: {{ include "superphenix-api.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "superphenix-api.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "superphenix-api.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Namespace of the operator Cluster CRs read for the AZ SPX versions.
Defaults to the release namespace.
*/}}
{{- define "superphenix-api.operatorNamespace" -}}
{{- dig "operator" "namespace" "" .Values.config | default .Release.Namespace }}
{{- end }}

{{/*
Name of the Secret holding the admin secret, under the admin-secret key.
*/}}
{{- define "superphenix-api.adminSecretName" -}}
{{- .Values.adminSecret.secretName | default (printf "%s-admin" (include "superphenix-api.fullname" .)) }}
{{- end }}

{{/*
Admin secret set in the configuration (config.adminHttp.authSecret), if any. The chart then stores it
in the admin Secret instead of generating one, so that the clients already using it keep working.
*/}}
{{- define "superphenix-api.configuredAdminSecret" -}}
{{- dig "adminHttp" "authSecret" "" (.Values.config | default dict) }}
{{- end }}
