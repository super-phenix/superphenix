{{/*
Checks the values, failing with a message that names the faulty value:
- the platform values (.Values.superphenix), set by the Superphenix operator
- the products (.Values.products)
- the resources of the values repository
*/}}
{{- define "sfs-gitops.validate" -}}
{{- include "sfs-gitops.validate.platform" . }}
{{- include "sfs-gitops.validate.products" . }}
{{- include "sfs-gitops.validate.resources" . }}
{{- end }}

{{- define "sfs-gitops.validate.platform" -}}
{{- $superphenix := .Values.superphenix }}
{{- if not (kindIs "map" $superphenix) }}
{{- fail "superphenix must be a map: the platform values are set by the Superphenix operator" }}
{{- end }}
{{- range $key := list "organization" "project" "namespace" "appProject" "availabilityZones" }}
{{- if not (get $superphenix $key) }}
{{- fail (printf "superphenix.%s is not set: the platform values are set by the Superphenix operator" $key) }}
{{- end }}
{{- end }}
{{- if not (kindIs "slice" $superphenix.availabilityZones) }}
{{- fail "superphenix.availabilityZones must be a list" }}
{{- end }}
{{- range $zone := $superphenix.availabilityZones }}
{{- range $productKey, $offer := $zone.products | default dict }}
{{- if not (and $offer.chart $offer.chart.repoURL $offer.chart.targetRevision) }}
{{- fail (printf "superphenix: %s has no chart in %s" $productKey $zone.name) }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}

{{- define "sfs-gitops.validate.products" -}}
{{- range $productKey, $product := .Values.products | default dict }}
{{- if not (has $product.scope (list "resource" "availabilityZone")) }}
{{- fail (printf "products.%s.scope must be resource or availabilityZone, not %q" $productKey (toString $product.scope)) }}
{{- end }}
{{- if not $product.prefix }}
{{- fail (printf "products.%s.prefix is required" $productKey) }}
{{- end }}
{{- if not (and (kindIs "slice" $product.valuesKeys) $product.valuesKeys) }}
{{- fail (printf "products.%s.valuesKeys must be a non-empty list of the chart values holding its resources" $productKey) }}
{{- end }}
{{- end }}
{{- end }}

{{- define "sfs-gitops.validate.resources" -}}
{{- $products := .Values.products | default dict }}
{{- $zones := dict }}
{{- range .Values.superphenix.availabilityZones }}
{{- $_ := set $zones .name . }}
{{- end }}

{{- /* Every top-level value other than the chart settings is a product. */}}
{{- range $productKey, $resources := omit .Values "superphenix" "products" "application" }}
{{- $product := get $products $productKey }}
{{- if not $product }}
{{- fail (printf "%q is not a product, expected one of: %s" $productKey (keys $products | sortAlpha | join ", ")) }}
{{- end }}
{{- if not (kindIs "map" $resources) }}
{{- fail (printf "%s must be a map" $productKey) }}
{{- end }}

{{- $valuesKeys := $product.valuesKeys }}
{{- if eq $product.scope "availabilityZone" }}
{{- range $valuesKey, $_ := $resources }}
{{- if not (has $valuesKey $valuesKeys) }}
{{- fail (printf "%s.%s is not a value of %s, expected one of: %s" $productKey $valuesKey $productKey ($valuesKeys | sortAlpha | join ", ")) }}
{{- end }}
{{- end }}
{{- $offered := false }}
{{- range $zones }}{{ if get (.products | default dict) $productKey }}{{ $offered = true }}{{ end }}{{ end }}
{{- if and $resources (not $offered) }}
{{- fail (printf "%s is not available in any availability zone of the project" $productKey) }}
{{- end }}

{{- else }}
{{- /* With a single values key, the resources are directly under the product, otherwise grouped
       by values key. */}}
{{- $byValuesKey := dict (first $valuesKeys) $resources }}
{{- if gt (len $valuesKeys) 1 }}
{{- $byValuesKey = $resources }}
{{- range $valuesKey, $group := $resources }}
{{- if not (has $valuesKey $valuesKeys) }}
{{- fail (printf "%s.%s is not a value of %s, expected one of: %s" $productKey $valuesKey $productKey ($valuesKeys | sortAlpha | join ", ")) }}
{{- end }}
{{- if not (kindIs "map" $group) }}
{{- fail (printf "%s.%s must be a map" $productKey $valuesKey) }}
{{- end }}
{{- end }}
{{- end }}
{{- $localIDs := dict }}
{{- range $valuesKey, $group := $byValuesKey }}
{{- range $localID, $resource := $group }}
{{- $where := printf "%s.%s" $productKey $localID }}
{{- if gt (len $valuesKeys) 1 }}{{ $where = printf "%s.%s.%s" $productKey $valuesKey $localID }}{{ end }}
{{- /* The local ID names the Application of the resource. */}}
{{- with get $localIDs $localID }}
{{- fail (printf "%s: the local ID is also used by %s" $where .) }}
{{- end }}
{{- $_ := set $localIDs $localID $where }}
{{- /* Local IDs are label values; UUIDs are reserved for the resources created through the API. */}}
{{- if not (regexMatch "^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$" $localID) }}
{{- fail (printf "%s: the local ID must be a lowercase RFC 1123 label of at most 63 characters" $where) }}
{{- end }}
{{- if regexMatch "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$" $localID }}
{{- fail (printf "%s: UUIDs are reserved for the resources created through the Superphenix API" $where) }}
{{- end }}
{{- if not (kindIs "map" $resource) }}
{{- fail (printf "%s must be a map" $where) }}
{{- end }}
{{- $location := toString ($resource.location | default "") }}
{{- $zone := get $zones $location }}
{{- if not $zone }}
{{- fail (printf "%s: location %q is not an availability zone of the project (available: %s)" $where $location (keys $zones | sortAlpha | join ", ")) }}
{{- end }}
{{- $offer := get ($zone.products | default dict) $productKey }}
{{- if not $offer }}
{{- fail (printf "%s: %s is not available in %s" $where $productKey $location) }}
{{- end }}
{{- if and $product.versionKey $offer.versions }}
{{- $version := toString (get $resource $product.versionKey | default "") }}
{{- if not (hasKey $offer.versions $version) }}
{{- fail (printf "%s: %s %q is not available in %s (available: %s)" $where $product.versionKey $version $location (keys $offer.versions | sortAlpha | join ", ")) }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
