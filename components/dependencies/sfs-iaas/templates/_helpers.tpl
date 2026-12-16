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
Returns the peerings of a VPC as YAML: {"peerings": [{"remoteVpc", "localConnectIP", "routes": [{"cidr", "nextHopIP"}]}]}

A peer is referenced by its localID when it belongs to the project, or by its effectiveID otherwise.
Kube-OVN connects the two VPC routers with a pair of router ports that must sit in the same
network: both VPCs must declare the peering, and each side must find the same range without
knowing the other's values. The range is a /30 of 169.254.0.0/16 derived from a hash of the two
effectiveIDs (sorted, so both sides compute the same one); the VPC with the lowest effectiveID
takes the first address, the other the second. 169.254.0.0/24 and 169.254.255.0/24 (reserved by
RFC 3927) and 169.254.169.0/24 (metadata services) are never used.

The families of the link follow the protocol of the subnets of the VPC (IPv4, IPv6 or Dual, both
when the VPC has no subnet in the values). The IPv6 link uses the ULA fd00:169:254::/48, reserved
for peerings: it is the image of the IPv4 link, 169.254.X.Y/P giving fd00:169:254::XXYY/(96+P),
so the overrides below and the overlap checks apply to both families.

The range can be overridden with .range (a /30 of 169.254.0.0/16, the addresses are still
assigned by effectiveID order), or both addresses with .localConnectIP (169.254.x.y/z, z between
16 and 30) and .remoteConnectIP. The peer must then set the same range, or the mirrored addresses.

The networks of the peerings of a VPC cannot overlap, the rendering fails otherwise. Two peers may
hash to the same range: the ranges are computed independently on each side, so a collision cannot
be solved automatically, one of the peerings must override its range.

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
{{- $ipv4CIDR := "^(25[0-5]|2[0-4][0-9]|1?[0-9]{1,2})(\\.(25[0-5]|2[0-4][0-9]|1?[0-9]{1,2})){3}/([0-9]|[12][0-9]|3[0-2])$" }}
{{- $peers := dict }}
{{- $ipv6CIDR := "^[0-9a-fA-F]{0,4}(:[0-9a-fA-F]{0,4}){2,7}/([0-9]|[1-9][0-9]|1[01][0-9]|12[0-8])$" }}
{{- $ranges := list }}

{{- $families := include "sfs-iaas.vpcFamilies" (dict "root" $root "localID" $localID "vpc" $vpc) | fromYaml }}
{{- $ipv4 := $families.ipv4 }}
{{- $ipv6 := $families.ipv6 }}
{{- if and $peerings (not (or $ipv4 $ipv6)) }}
{{-   fail (printf "vpcs.%s: the protocol of its subnets must be IPv4, IPv6 or Dual to peer it" $localID) }}
{{- end }}
{{- $result := list }}
{{- range $index, $peering := $peerings }}
{{-   $ref := required (printf "vpcs.%s.peerings[%d].vpc is required" $localID $index) $peering.vpc | toString }}

{{- /* Resolve the peer: a VPC of the project or an effectiveID */}}
{{-   $peerID := "" }}
{{-   $peerFamilies := dict "ipv4" true "ipv6" true }}
{{-   if hasKey ($root.Values.vpcs | default dict) $ref }}
{{-     $peer := get $root.Values.vpcs $ref }}
{{-     if ne (toString $peer.location) (toString $vpc.location) }}
{{-       fail (printf "vpcs.%s.peerings[%d]: VPC %s is in %q, peered VPCs must be in the same location (%q)" $localID $index $ref (toString $peer.location) (toString $vpc.location)) }}
{{-     end }}
{{-     $reciprocal := false }}
{{-     range ($peer.peerings | default list) }}
{{-       if has (toString .vpc) (list $localID $selfID) }}
{{-         $reciprocal = true }}
{{-       end }}
{{-     end }}
{{-     if not $reciprocal }}
{{-       fail (printf "vpcs.%s.peerings[%d]: VPC %s must also declare a peering to %s" $localID $index $ref $localID) }}
{{-     end }}
{{-     $peerID = include "sfs-iaas.spxEID" (dict "projectID" $root.Values.projectID "localID" $ref) }}
{{-     $peerFamilies = include "sfs-iaas.vpcFamilies" (dict "root" $root "localID" $ref "vpc" $peer) | fromYaml }}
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
{{-       if has (mod . $size) (list 0 (sub $size 1)) }}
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
{{-     $peerValue = add $start (ternary 2 1 $first) }}
{{-   end }}

{{- /* The networks of the peerings of a VPC cannot overlap */}}
{{-   range $ranges }}
{{-     if and (lt $start (add .start .size)) (lt .start (add $start $size)) }}
{{-       fail (printf "vpcs.%s.peerings: the ranges of peers %s and %s overlap (169.254.%d.%d/%d), set range or localConnectIP/remoteConnectIP on one of them" $localID .ref $ref (div $start 256) (mod $start 256) $prefix) }}
{{-     end }}
{{-   end }}
{{-   $ranges = append $ranges (dict "start" $start "size" $size "ref" $ref) }}
{{- /* The IPv6 link is the image of the IPv4 one in fd00:169:254::/112: 169.254.X.Y/P is fd00:169:254::XXYY/(96+P) */}}
{{-   $localConnectIPs := list }}
{{-   $nextHopIP := "" }}
{{-   $nextHopIP6 := "" }}
{{-   if $ipv4 }}
{{-     $localConnectIPs = append $localConnectIPs (printf "169.254.%d.%d/%d" (div $localValue 256) (mod $localValue 256) $prefix) }}
{{-     $nextHopIP = printf "169.254.%d.%d" (div $peerValue 256) (mod $peerValue 256) }}
{{-   end }}
{{-   if $ipv6 }}
{{-     $localConnectIPs = append $localConnectIPs (printf "fd00:169:254::%x/%d" $localValue (add 96 $prefix)) }}
{{-     $nextHopIP6 = printf "fd00:169:254::%x" $peerValue }}
{{-   end }}

{{- /* CIDRs routed through the peering */}}
{{-   $routes := $peering.routes | default list }}
{{-   if not (kindIs "slice" $routes) }}
{{-     fail (printf "vpcs.%s.peerings[%d].routes must be a list" $localID $index) }}
{{-   end }}
{{-   $resolvedRoutes := list }}
{{-   range $routes }}
{{-     $route := toString . }}
{{-     if regexMatch $ipv4CIDR $route }}
{{-       if not $ipv4 }}
{{-         fail (printf "vpcs.%s.peerings[%d].routes: %s is IPv4 but the subnets of the VPC are IPv6 only" $localID $index $route) }}
{{-       end }}
{{-       if not $peerFamilies.ipv4 }}
{{-         fail (printf "vpcs.%s.peerings[%d].routes: %s is IPv4 but the subnets of VPC %s are IPv6 only" $localID $index $route $ref) }}
{{-       end }}
{{-       $resolvedRoutes = append $resolvedRoutes (dict "cidr" $route "nextHopIP" $nextHopIP) }}
{{-     else if regexMatch $ipv6CIDR $route }}
{{-       if not $ipv6 }}
{{-         fail (printf "vpcs.%s.peerings[%d].routes: %s is IPv6 but the subnets of the VPC are IPv4 only" $localID $index $route) }}
{{-       end }}
{{-       if not $peerFamilies.ipv6 }}
{{-         fail (printf "vpcs.%s.peerings[%d].routes: %s is IPv6 but the subnets of VPC %s are IPv4 only" $localID $index $route $ref) }}
{{-       end }}
{{-       $resolvedRoutes = append $resolvedRoutes (dict "cidr" $route "nextHopIP" $nextHopIP6) }}
{{-     else }}
{{-       fail (printf "vpcs.%s.peerings[%d].routes: %q is not an IPv4 or IPv6 CIDR" $localID $index $route) }}
{{-     end }}
{{-   end }}

{{-   $result = append $result (dict "remoteVpc" $peerID "localConnectIP" (join "," $localConnectIPs) "routes" $resolvedRoutes) }}
{{- end }}
{{- toYaml (dict "peerings" $result) }}
{{- end }}

{{/*
Returns the IP families of a VPC as YAML: {"ipv4": bool, "ipv6": bool}. They are those of the
subnets of the VPC in its location (protocol IPv4, IPv6 or Dual, Dual by default), both when the
VPC has no subnet in the values: its subnets may be created through the Superphenix API.

Usage: include "sfs-iaas.vpcFamilies" (dict "root" $ "localID" $localID "vpc" $vpc)
*/}}
{{- define "sfs-iaas.vpcFamilies" -}}
{{- $ipv4 := false }}
{{- $ipv6 := false }}
{{- $hasSubnet := false }}
{{- range $subnetID, $subnet := .root.Values.subnets | default dict }}
{{-   if and (eq (toString $subnet.vpc) $.localID) (eq (toString $subnet.location) (toString $.vpc.location)) }}
{{-     $hasSubnet = true }}
{{-     $protocol := $subnet.protocol | default "Dual" }}
{{-     if has $protocol (list "IPv4" "Dual") }}
{{-       $ipv4 = true }}
{{-     end }}
{{-     if has $protocol (list "IPv6" "Dual") }}
{{-       $ipv6 = true }}
{{-     end }}
{{-   end }}
{{- end }}
{{- toYaml (dict "ipv4" (or $ipv4 (not $hasSubnet)) "ipv6" (or $ipv6 (not $hasSubnet))) }}
{{- end }}
