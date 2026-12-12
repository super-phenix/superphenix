{{/*
Expand the name of the chart.
*/}}
{{- define "superphenix-operator.name" -}}
{{- .Chart.Name | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "superphenix-operator.fullname" -}}
{{- if contains .Chart.Name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "superphenix-operator.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "superphenix-operator.labels" -}}
helm.sh/chart: {{ include "superphenix-operator.chart" . }}
{{ include "superphenix-operator.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "superphenix-operator.selectorLabels" -}}
app.kubernetes.io/name: {{ include "superphenix-operator.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "superphenix-operator.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "superphenix-operator.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Get the health probe bind address.
*/}}
{{- define "superphenix-operator.healthProbeBindAddress" -}}
{{- if .Values.installOnClusterWithoutCNI -}}
{{- printf ":28765" -}}
{{- else -}}
{{- .Values.health.probeBindAddress -}}
{{- end -}}
{{- end -}}

{{/*
Get the health probe port.
*/}}
{{- define "superphenix-operator.healthProbePort" -}}
{{- $address := include "superphenix-operator.healthProbeBindAddress" . -}}
{{- (split ":" $address)._1 | default "8081" -}}
{{- end -}}

{{/*
Label selector matching the operator pods only.
The operator Deployment selector (selectorLabels) also matches the toolbox pods, which carry the
same labels plus app.kubernetes.io/component=toolbox. That selector is immutable, so resources that
must target the operator pods only (PDB, metrics Service, topology spread) exclude the toolbox.
*/}}
{{- define "superphenix-operator.operatorPodSelector" -}}
matchLabels:
  {{- include "superphenix-operator.selectorLabels" . | nindent 2 }}
matchExpressions:
  - key: app.kubernetes.io/component
    operator: NotIn
    values:
      - toolbox
{{- end }}

{{/*
Whether the metrics endpoint is enabled (metrics.bindAddress is not "0").
*/}}
{{- define "superphenix-operator.metricsEnabled" -}}
{{- $addr := toString .Values.metrics.bindAddress -}}
{{- if and $addr (ne $addr "0") -}}true{{- end -}}
{{- end -}}

{{/*
Get the metrics port from the bind address (defaults to 8443 when secure, 8080 otherwise).
*/}}
{{- define "superphenix-operator.metricsPort" -}}
{{- $parts := splitList ":" (toString .Values.metrics.bindAddress) -}}
{{- $port := "" -}}
{{- if gt (len $parts) 1 -}}{{- $port = last $parts -}}{{- end -}}
{{- if $port -}}
{{- $port -}}
{{- else if .Values.metrics.secure -}}
8443
{{- else -}}
8080
{{- end -}}
{{- end -}}

{{/*
Name of the metrics port (https when secure, http otherwise).
*/}}
{{- define "superphenix-operator.metricsPortName" -}}
{{- if .Values.metrics.secure -}}https{{- else -}}http{{- end -}}
{{- end -}}

{{/*
Fail the rendering if the operator security context has been weakened, unless explicitly allowed
through security.allowInsecureOverrides. This check is not applied to the toolbox.
*/}}
{{- define "superphenix-operator.validateSecurityContext" -}}
{{- if not (.Values.security).allowInsecureOverrides -}}
{{- $sc := .Values.securityContext | default dict -}}
{{- if ne (toString $sc.readOnlyRootFilesystem) "true" -}}
{{- fail "securityContext.readOnlyRootFilesystem must be true for the operator container. Set security.allowInsecureOverrides=true to bypass this check." -}}
{{- end -}}
{{- $podSeccomp := ((.Values.podSecurityContext | default dict).seccompProfile | default dict).type | default "" -}}
{{- $ctrSeccomp := ($sc.seccompProfile | default dict).type | default "" -}}
{{- $allowed := list "RuntimeDefault" "Localhost" -}}
{{- if not (or (has $podSeccomp $allowed) (has $ctrSeccomp $allowed)) -}}
{{- fail "podSecurityContext.seccompProfile.type (or securityContext.seccompProfile.type) must be RuntimeDefault or Localhost. Set security.allowInsecureOverrides=true to bypass this check." -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
Render topologySpreadConstraints, defaulting the labelSelector of each entry to the operator pods
(excluding the toolbox) when it is not set. String values go through tpl.
*/}}
{{- define "superphenix-operator.topologySpreadConstraints" -}}
{{- $constraints := list -}}
{{- range .Values.topologySpreadConstraints -}}
{{- $c := deepCopy . -}}
{{- if not (hasKey $c "labelSelector") -}}
{{- $_ := set $c "labelSelector" (include "superphenix-operator.operatorPodSelector" $ | fromYaml) -}}
{{- end -}}
{{- $constraints = append $constraints $c -}}
{{- end -}}
{{- tpl (toYaml $constraints) . -}}
{{- end -}}
