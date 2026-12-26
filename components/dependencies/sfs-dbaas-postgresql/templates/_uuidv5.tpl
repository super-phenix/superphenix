{{/*
Computes the RFC 4122 version 5 UUID of .NAME in the namespace .NS: SHA-1 over the 16 bytes of
the namespace followed by the name, with the version and variant bits set. It returns the same
value as Go's uuid.NewSHA1 and Python's uuid.uuid5, and replaces the uuidv5 ArgoCD plugin.

Helm cannot decode hexadecimal but b64dec returns raw bytes, so the namespace is converted from
hexadecimal to base64 and decoded. Each group of 3 bytes (6 hexadecimal digits) gives 4 base64
characters; the last byte gives 2 characters and the padding.

Keep this file identical in every chart (up to the template name): components/dependencies/uuidv5/uuidv5_test.go
checks it.

Usage: include "sfs-dbaas-postgresql.getUUIDv5" (dict "NS" "<uuid>" "NAME" "<name>")
*/}}
{{- define "sfs-dbaas-postgresql.getUUIDv5" -}}
{{- $ns := .NS | toString | lower | replace "-" "" -}}
{{- if not (regexMatch "^[0-9a-f]{32}$" $ns) -}}
{{- fail (printf "uuidv5: namespace %q is not a UUID" (toString .NS)) -}}
{{- end -}}
{{- $digits := "0123456789abcdef" -}}
{{- $alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/" -}}
{{- $sextets := list -}}
{{- range $group := until 6 -}}
{{-   $start := mul $group 6 -}}
{{-   $size := ternary 2 6 (eq $group 5) -}}
{{-   $value := 0 -}}
{{-   range $i := until $size -}}
{{-     $digit := substr (add $start $i | int) (add $start $i 1 | int) $ns -}}
{{-     $value = add (mul $value 16) (len (index (splitList $digit $digits) 0)) -}}
{{-   end -}}
{{-   if eq $size 6 -}}
{{-     $sextets = concat $sextets (list (div $value 262144) (mod (div $value 4096) 64) (mod (div $value 64) 64) (mod $value 64)) -}}
{{-   else -}}
{{-     $sextets = concat $sextets (list (div $value 4) (mul (mod $value 4) 16)) -}}
{{-   end -}}
{{- end -}}
{{- $encoded := "" -}}
{{- range $sextet := $sextets -}}
{{-   $encoded = printf "%s%s" $encoded (substr ($sextet | int) (add $sextet 1 | int) $alphabet) -}}
{{- end -}}
{{- $hash := sha1sum (printf "%s%s" (b64dec (printf "%s==" $encoded)) (toString .NAME)) -}}
{{- $variant := len (index (splitList (substr 16 17 $hash) $digits) 0) -}}
{{- printf "%s-%s-5%s-%x%s-%s" (substr 0 8 $hash) (substr 8 12 $hash) (substr 13 16 $hash) (add 8 (mod $variant 4)) (substr 17 20 $hash) (substr 20 32 $hash) -}}
{{- end -}}
