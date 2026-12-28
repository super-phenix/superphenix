{{/*
Expand the name of the chart.
*/}}
{{- define "sfs-iaas.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "sfs-iaas.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "sfs-iaas.labels" -}}
helm.sh/chart: {{ include "sfs-iaas.chart" . }}
{{ include "sfs-iaas.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.Version | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- with .Values.global.labels }}
{{ . | toYaml }}
{{- end }}
superphenix.net/gitops: {{ .Values.gitops | quote }}
superphenix.net/organizationID: spx-{{ .Values.organizationID }}
superphenix.net/organizationName: {{ .Values.organizationName | quote }}
superphenix.net/projectID: spx-{{ .Values.projectID }}
superphenix.net/projectName: {{ .Values.projectName | quote }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "sfs-iaas.selectorLabels" -}}
app.kubernetes.io/name: {{ include "sfs-iaas.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Returns the SPX effective ID of a resource
*/}}
{{- define "sfs-iaas.spxEID" -}}
{{ printf "spx-%s" (include "sfs-iaas.getUUIDv5" (dict "NS" .projectID "NAME" .localID)) }}
{{- end }}


{{/*
Returns "true" or "false".

The values come from the users and must never be written as they are in a manifest: a line break would let
them add any resource, such as a VPC of another project. Strings go through quote, numbers through int and
booleans through this helper. TestValuesCannotInjectManifests checks every value.

Usage: include "sfs-iaas.bool" .enabled
*/}}
{{- define "sfs-iaas.bool" -}}
{{- eq (toString . | lower) "true" }}
{{- end }}

{{/*
Returns the replication strategy for a project
*/}}
{{- define "sfs-iaas.replicationStrategy" -}}
{{- with .Values.replication }}

{{- $replicationEnabled := true }}
{{- $class := .schedule }}

{{- range $az, $strategy := .availabilityZones }}
{{- if eq $az $.Values.location }}

{{- $replicationEnabled = $strategy.enabled }}
{{- with $strategy.schedule }}
{{- $class = . }}
{{- end }}

{{- end }}
{{- end }}

{{- if and $replicationEnabled $class }}
replication.superphenix.net/classSelector: {{ $class | quote }}
{{- end }}

{{- end }}
{{- end }}

{{/*
Returns the peerings of a VPC as YAML:
  spec: [{remoteVpc, localConnectIP}], the peerings for Kube-OVN
  declared: [{remoteVpc, type, range, localConnectIP, remoteConnectIP}], the peerings as set in the values. They
    are stored in an annotation read by superphenix-controller (storedPeering), like the ones set through the API

A peer is referenced by its localID when it belongs to the project, or by its effectiveID otherwise.
Kube-OVN connects the two VPC routers with a pair of router ports that must sit in the same
network: both VPCs must declare the peering (it is up to the users, it is not checked), and each
side must find the same range without knowing the other's values. The range is a /30 of
169.254.0.0/16 derived from a hash of the two effectiveIDs (sorted, so both sides compute the same
one); the VPC with the lowest effectiveID takes the first address, the other the second.
169.254.0.0/24 and 169.254.255.0/24 (reserved by RFC 3927) and 169.254.169.0/24 (metadata services)
are never used.

The link is always dual-stack, whatever the protocol of the subnets of the VPC: an unused address
is harmless, and the link does not change when subnets are added. The IPv6 link uses the ULA
fd00:169:254::/48, reserved for peerings: it is the image of the IPv4 link, 169.254.X.Y/P giving
fd00:169:254::XXYY/(96+P), so the overrides below and the overlap checks apply to both families.

The range can be overridden with .range (a /30 of 169.254.0.0/16, the addresses are still
assigned by effectiveID order), or both addresses with .localConnectIP (169.254.x.y/z, z between
16 and 30) and .remoteConnectIP. The peer must then set the same range, or the mirrored addresses.

The networks of the peerings of a VPC cannot overlap, the rendering fails otherwise. Two peers may
hash to the same range: the ranges are computed independently on each side, so a collision cannot
be solved automatically, one of the peerings must override its range.

A peer cannot have the ID of a subnet of the VPC, i.e. the same localID: Kube-OVN names the router
ports <vpc>-<peer> and <vpc>-<subnet>, the peering would replace the gateway of the subnet.

Usage: include "sfs-iaas.vpcPeerings" (dict "root" $ "localID" $localID "vpc" $vpc)
*/}}
{{- define "sfs-iaas.vpcPeerings" -}}
{{- $root := .root }}
{{- $localID := .localID }}
{{- $vpc := .vpc }}
{{- $maxPeerings := 16 }}
{{- $selfID := include "sfs-iaas.spxEID" (dict "projectID" $root.Values.projectID "localID" $localID) }}
{{- $peerings := $vpc.peerings | default list }}
{{- if not (kindIs "slice" $peerings) }}
{{- fail (printf "vpcs.%s.peerings must be a list" $localID) }}
{{- end }}
{{- if gt (len $peerings) $maxPeerings }}
{{- fail (printf "vpcs.%s.peerings has %d peers, at most %d are allowed" $localID (len $peerings) $maxPeerings) }}
{{- end }}
{{- $digits := "0123456789abcdef" }}
{{- $peers := dict }}
{{- $ranges := list }}
{{- $subnets := dict }}
{{- if $peerings }}
{{-   range $subnetLocalID, $subnet := $root.Values.subnets }}
{{-     if eq (toString $subnet.vpc) $localID }}
{{-       $_ := set $subnets (include "sfs-iaas.spxEID" (dict "projectID" $root.Values.projectID "localID" $subnetLocalID)) $subnetLocalID }}
{{-     end }}
{{-   end }}
{{- end }}

{{- $spec := list }}
{{- $declared := list }}
{{- range $index, $peering := $peerings }}
{{-   $ref := required (printf "vpcs.%s.peerings[%d].vpc is required" $localID $index) $peering.vpc | toString }}

{{- /* Resolve the peer: a VPC of the project or an effectiveID */}}
{{-   $peerID := "" }}
{{-   $declaration := dict }}
{{-   if hasKey ($root.Values.vpcs | default dict) $ref }}
{{-     $peer := get $root.Values.vpcs $ref }}
{{-     if ne (toString $peer.location) (toString $vpc.location) }}
{{-       fail (printf "vpcs.%s.peerings[%d]: VPC %s is in %q, peered VPCs must be in the same location (%q)" $localID $index $ref (toString $peer.location) (toString $vpc.location)) }}
{{-     end }}
{{-     $peerID = include "sfs-iaas.spxEID" (dict "projectID" $root.Values.projectID "localID" $ref) }}
{{-     $_ := set $declaration "type" "internal" }}
{{-   else if regexMatch "^spx-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$" $ref }}
{{-     $peerID = $ref }}
{{-   else }}
{{-     fail (printf "vpcs.%s.peerings[%d].vpc: %q is neither a VPC of the project nor an effectiveID (spx-<uuid>)" $localID $index $ref) }}
{{-   end }}
{{-   if eq $peerID $selfID }}
{{-     fail (printf "vpcs.%s.peerings[%d]: a VPC cannot peer with itself" $localID $index) }}
{{-   end }}
{{-   if hasKey $peers $peerID }}
{{-     fail (printf "vpcs.%s.peerings[%d]: VPC %s is already peered" $localID $index $ref) }}
{{-   end }}
{{-   $_ := set $peers $peerID $ref }}
{{-   if hasKey $subnets $peerID }}
{{-     fail (printf "vpcs.%s.peerings[%d]: %s is also the ID of subnet %s of the VPC, rename one of them" $localID $index $ref (get $subnets $peerID)) }}
{{-   end }}
{{-   $_ := set $declaration "remoteVpc" $peerID }}
{{-   range $field := list "range" "localConnectIP" "remoteConnectIP" }}
{{-     with get $peering $field }}
{{-       $_ := set $declaration $field (toString .) }}
{{-     end }}
{{-   end }}
{{-   $declared = append $declared $declaration }}

{{- /* Pick the addresses: explicit IPs, an explicit /30, or a /30 derived from a hash */}}
{{-   $pair := list $selfID $peerID | sortAlpha }}
{{-   $first := eq (first $pair) $selfID }}
{{-   $octet := "(25[0-5]|2[0-4][0-9]|1?[0-9]{1,2})" }}
{{-   $start := 0 }}
{{-   $size := 4 }}
{{-   $prefix := 30 }}
{{-   $localValue := 0 }}
{{-   $peerValue := 0 }}
{{-   if and $peering.range (or $peering.localConnectIP $peering.remoteConnectIP) }}
{{-     fail (printf "vpcs.%s.peerings[%d]: range and localConnectIP/remoteConnectIP are mutually exclusive" $localID $index) }}
{{-   end }}
{{-   if or $peering.localConnectIP $peering.remoteConnectIP }}
{{-     $local := required (printf "vpcs.%s.peerings[%d].localConnectIP is required with remoteConnectIP" $localID $index) $peering.localConnectIP | toString }}
{{-     $remote := required (printf "vpcs.%s.peerings[%d].remoteConnectIP is required with localConnectIP" $localID $index) $peering.remoteConnectIP | toString }}
{{-     if not (regexMatch (printf "^169\\.254\\.%s\\.%s/(1[6-9]|2[0-9]|30)$" $octet $octet) $local) }}
{{-       fail (printf "vpcs.%s.peerings[%d].localConnectIP: %q must be an address of 169.254.0.0/16 with a prefix between /16 and /30 (169.254.x.y/z)" $localID $index $local) }}
{{-     end }}
{{-     if not (regexMatch (printf "^169\\.254\\.%s\\.%s$" $octet $octet) $remote) }}
{{-       fail (printf "vpcs.%s.peerings[%d].remoteConnectIP: %q must be an address of 169.254.0.0/16, without prefix" $localID $index $remote) }}
{{-     end }}
{{-     $localParts := regexSplit "[./]" $local -1 }}
{{-     $remoteParts := splitList "." $remote }}
{{-     $prefix = atoi (index $localParts 4) }}
{{-     $size = 1 }}
{{-     range until (int (sub 32 $prefix)) }}
{{-       $size = mul $size 2 }}
{{-     end }}
{{-     $localValue = add (mul (atoi (index $localParts 2)) 256) (atoi (index $localParts 3)) }}
{{-     $peerValue = add (mul (atoi (index $remoteParts 2)) 256) (atoi (index $remoteParts 3)) }}
{{-     $start = mul (div $localValue $size) $size }}
{{-     if or (ne (div $peerValue $size) (div $localValue $size)) (eq $localValue $peerValue) }}
{{-       fail (printf "vpcs.%s.peerings[%d]: localConnectIP %s and remoteConnectIP %s must be two different addresses of the same network" $localID $index $local $remote) }}
{{-     end }}
{{-     range (list $localValue $peerValue) }}
{{-       if or (eq (mod . $size) 0) (eq (mod . $size) (sub $size 1)) }}
{{-         fail (printf "vpcs.%s.peerings[%d]: %s is the network or broadcast address of %s" $localID $index (printf "169.254.%d.%d" (div . 256) (mod . 256)) $local) }}
{{-       end }}
{{-     end }}
{{-   else }}
{{-     if $peering.range }}
{{-       $range := toString $peering.range }}
{{-       if not (regexMatch (printf "^169\\.254\\.%s\\.%s/30$" $octet $octet) $range) }}
{{-         fail (printf "vpcs.%s.peerings[%d].range: %q must be a /30 of 169.254.0.0/16" $localID $index $range) }}
{{-       end }}
{{-       $parts := regexSplit "[./]" $range -1 }}
{{-       $start = add (mul (atoi (index $parts 2)) 256) (atoi (index $parts 3)) }}
{{-       if ne (mod $start 4) 0 }}
{{-         fail (printf "vpcs.%s.peerings[%d].range: %q is not the network address of a /30" $localID $index $range) }}
{{-       end }}
{{-     else }}
{{- /* First 5 hexadecimal digits of the hash of the pair, over 253 /24 (1-254 without 169) of 64 /30 */}}
{{-       $hash := sha256sum (join "/" $pair) }}
{{-       $value := 0 }}
{{-       range $i := until 5 }}
{{-         $digit := substr $i (add1 $i | int) $hash }}
{{-         $value = add (mul $value 16) (len (index (splitList $digit $digits) 0)) }}
{{-       end }}
{{-       $block := mod $value (mul 253 64) }}
{{-       $third := add 1 (div $block 64) }}
{{-       if ge $third 169 }}
{{-         $third = add1 $third }}
{{-       end }}
{{-       $start = add (mul $third 256) (mul (mod $block 64) 4) }}
{{-     end }}
{{-     $localValue = add $start (ternary 1 2 $first) }}
{{-   end }}

{{- /* The networks of the peerings of a VPC cannot overlap */}}
{{-   range $ranges }}
{{-     if and (lt $start (add .start .size)) (lt .start (add $start $size)) }}
{{-       fail (printf "vpcs.%s.peerings: the ranges of peers %s and %s overlap (169.254.%d.%d/%d), set range or localConnectIP/remoteConnectIP on one of them" $localID .ref $ref (div $start 256) (mod $start 256) $prefix) }}
{{-     end }}
{{-   end }}
{{-   $ranges = append $ranges (dict "start" $start "size" $size "ref" $ref) }}
{{- /* The IPv6 link is the image of the IPv4 one in fd00:169:254::/112: 169.254.X.Y/P is fd00:169:254::XXYY/(96+P) */}}
{{-   $localConnectIP := printf "169.254.%d.%d/%d,fd00:169:254::%x/%d" (div $localValue 256) (mod $localValue 256) $prefix $localValue (add 96 $prefix) }}
{{-   $spec = append $spec (dict "remoteVpc" $peerID "localConnectIP" $localConnectIP) }}
{{- end }}
{{- toYaml (dict "spec" $spec "declared" $declared) }}
{{- end }}

