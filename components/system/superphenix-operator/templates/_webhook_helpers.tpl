{{/*
Name of the Service fronting the validating webhook server.
*/}}
{{- define "superphenix-operator.webhookServiceName" -}}
{{- printf "%s-webhook" (include "superphenix-operator.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Name of the Secret holding the webhook serving certificate.
*/}}
{{- define "superphenix-operator.webhookSecretName" -}}
{{- printf "%s-webhook-tls" (include "superphenix-operator.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Directory where the webhook serving certificate is mounted in the operator container.
*/}}
{{- define "superphenix-operator.webhookCertPath" -}}
/etc/superphenix/webhook-certs
{{- end -}}
