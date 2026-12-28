package vpc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// The address picking below mirrors the "sfs-iaas.vpcPeerings" helper of the sfs-iaas chart (GitOps) so
// that a VPC managed by GitOps and a VPC managed by the API compute the same link when they peer.
// Any change here must be done in the chart too (see TestDefaultLinkMatchesGitOps).
//
// A peering connects the routers of two VPCs with a pair of addresses of the same network:
//   - by default a /30 of 169.254.0.0/16 derived from a hash of the two effective IDs (sorted, so both
//     sides compute the same one), the VPC with the lowest effective ID takes the first address;
//   - 169.254.0.0/24 and 169.254.255.0/24 (RFC 3927) and 169.254.169.0/24 (metadata services) are never
//     picked by the hash;
//   - the link is always dual-stack: 169.254.X.Y/P has the IPv6 image fd00:169:254::XXYY/(96+P).

const (
	// peeringHashBlocks is the number of /30 the hash picks from: 253 /24 (1-254 without 169) of 64 /30
	peeringHashBlocks = 253 * 64
	// metadataThirdOctet is the /24 of 169.254.0.0/16 used by metadata services, never picked by the hash
	metadataThirdOctet = 169
	// minLinkPrefix and maxLinkPrefix bound the prefix of an overridden link
	minLinkPrefix = 16
	maxLinkPrefix = 30
	// defaultLinkPrefix is the prefix of the links picked by the hash or overridden with a range
	defaultLinkPrefix = 30
	// ipv6LinkPrefixOffset converts an IPv4 link prefix to the prefix of its IPv6 image
	ipv6LinkPrefixOffset = 96
)

var (
	linkLocalV4 = netip.MustParsePrefix("169.254.0.0/16")
	linkV6      = netip.MustParsePrefix("fd00:169:254::/112")
)

// peeringLink is the network of a peering, as offsets in 169.254.0.0/16 (third octet * 256 + fourth)
type peeringLink struct {
	start  int // network address
	prefix int
	local  int // address of this VPC
	remote int // address of the peer, -1 when unknown
	// noIPv4 and noIPv6 are set when the link read from a VPC lacks an address family, only possible with a
	// spec written outside of the API and the chart
	noIPv4, noIPv6 bool
}

func (l peeringLink) size() int {
	return 1 << (32 - l.prefix)
}

func (l peeringLink) overlaps(o peeringLink) bool {
	return l.start < o.start+o.size() && o.start < l.start+l.size()
}

func (l peeringLink) sameNetwork(o peeringLink) bool {
	return l.start == o.start && l.prefix == o.prefix
}

// mirror returns the link as seen from the peer
func (l peeringLink) mirror() peeringLink {
	l.local, l.remote = l.remote, l.local
	return l
}

// isHost reports whether the offset is a usable address of the link (not the network or broadcast address)
func (l peeringLink) isHost(offset int) bool {
	return offset > l.start && offset < l.start+l.size()-1
}

// otherHost returns the address of the peer when it can be deduced from the network (/30), -1 otherwise
func (l peeringLink) otherHost() int {
	if l.prefix != defaultLinkPrefix || !l.isHost(l.local) {
		return -1
	}
	return 2*l.start + 3 - l.local
}

// network returns the IPv4 network of the link (169.254.x.y/z)
func (l peeringLink) network() string {
	return fmt.Sprintf("%s/%d", linkIPv4(l.start), l.prefix)
}

// localIPv4 returns the IPv4 address of this VPC with its prefix
func (l peeringLink) localIPv4() string {
	return fmt.Sprintf("%s/%d", linkIPv4(l.local), l.prefix)
}

// localIPv6 returns the IPv6 address of this VPC with its prefix
func (l peeringLink) localIPv6() string {
	return fmt.Sprintf("%s/%d", linkIPv6(l.local), l.prefix+ipv6LinkPrefixOffset)
}

// connectIP returns the localConnectIP of the Kube-OVN peering, always dual-stack
func (l peeringLink) connectIP() string {
	return l.localIPv4() + "," + l.localIPv6()
}

// isNextHop reports whether ip is the address of the peer, in a family of the link. When the address of the
// peer is unknown, any address of the link other than the one of this VPC is accepted.
func (l peeringLink) isNextHop(ip netip.Addr) bool {
	offset, ok := linkOffset(ip)
	if !ok || !l.hasFamilyOf(ip) {
		return false
	}
	if l.remote >= 0 {
		return offset == l.remote
	}
	return l.isHost(offset) && offset != l.local
}

func (l peeringLink) hasFamilyOf(ip netip.Addr) bool {
	if ip.Unmap().Is4() {
		return !l.noIPv4
	}
	return !l.noIPv6
}

func linkIPv4(offset int) string {
	return fmt.Sprintf("169.254.%d.%d", offset/256, offset%256)
}

func linkIPv6(offset int) string {
	return fmt.Sprintf("fd00:169:254::%x", offset)
}

// linkOffset returns the offset of an address of 169.254.0.0/16 or of its IPv6 image fd00:169:254::/112
func linkOffset(ip netip.Addr) (int, bool) {
	ip = ip.Unmap()
	switch {
	case ip.Is4() && linkLocalV4.Contains(ip):
		b := ip.As4()
		return int(b[2])*256 + int(b[3]), true
	case ip.Is6() && linkV6.Contains(ip):
		b := ip.As16()
		return int(b[14])*256 + int(b[15]), true
	default:
		return 0, false
	}
}

// isFirst reports whether selfID takes the first address of the link, the order used by GitOps (sortAlpha)
func isFirst(selfID, peerID string) bool {
	return selfID < peerID
}

// rankedLink returns the link of a network where the addresses are assigned by effective ID order
func rankedLink(start, prefix int, first bool) peeringLink {
	if first {
		return peeringLink{start: start, prefix: prefix, local: start + 1, remote: start + 2}
	}
	return peeringLink{start: start, prefix: prefix, local: start + 2, remote: start + 1}
}

// defaultLinkStart returns the /30 picked for a pair of VPCs from a hash of their effective IDs
func defaultLinkStart(a, b string) int {
	if b < a {
		a, b = b, a
	}
	sum := sha256.Sum256([]byte(a + "/" + b))
	// First 5 hexadecimal digits of the hash, cannot fail
	value, _ := strconv.ParseInt(hex.EncodeToString(sum[:])[:5], 16, 64)
	block := int(value) % peeringHashBlocks
	third := 1 + block/64
	if third >= metadataThirdOctet {
		third++
	}
	return third*256 + (block%64)*4
}

// defaultLink returns the link of a peering without override
func defaultLink(selfID, peerID string) peeringLink {
	return rankedLink(defaultLinkStart(selfID, peerID), defaultLinkPrefix, isFirst(selfID, peerID))
}

// parseLinkRange parses a range override: a /30 of 169.254.0.0/16
func parseLinkRange(s string) (int, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() != defaultLinkPrefix || !linkLocalV4.Contains(prefix.Addr()) {
		return 0, fmt.Errorf("range %q must be a /30 of 169.254.0.0/16", s)
	}
	if prefix.Masked() != prefix {
		return 0, fmt.Errorf("range %q is not the network address of a /30", s)
	}
	offset, _ := linkOffset(prefix.Addr())
	return offset, nil
}

// parseLinkAddresses parses an address override: localConnectIP (169.254.x.y/z) and remoteConnectIP (169.254.x.y)
func parseLinkAddresses(local, remote string) (peeringLink, error) {
	localPrefix, err := netip.ParsePrefix(strings.TrimSpace(local))
	if err != nil || !localPrefix.Addr().Is4() || !linkLocalV4.Contains(localPrefix.Addr()) ||
		localPrefix.Bits() < minLinkPrefix || localPrefix.Bits() > maxLinkPrefix {
		return peeringLink{}, fmt.Errorf("localConnectIP %q must be an address of 169.254.0.0/16 with a prefix between /%d and /%d (169.254.x.y/z)", local, minLinkPrefix, maxLinkPrefix)
	}
	remoteAddr, err := netip.ParseAddr(strings.TrimSpace(remote))
	if err != nil || !remoteAddr.Is4() || !linkLocalV4.Contains(remoteAddr) {
		return peeringLink{}, fmt.Errorf("remoteConnectIP %q must be an address of 169.254.0.0/16, without prefix", remote)
	}

	localOffset, _ := linkOffset(localPrefix.Addr())
	remoteOffset, _ := linkOffset(remoteAddr)
	link := peeringLink{prefix: localPrefix.Bits(), local: localOffset, remote: remoteOffset}
	link.start = localOffset / link.size() * link.size()

	if remoteOffset/link.size() != localOffset/link.size() || localOffset == remoteOffset {
		return peeringLink{}, fmt.Errorf("localConnectIP %s and remoteConnectIP %s must be two different addresses of the same network", local, remote)
	}
	for _, offset := range []int{localOffset, remoteOffset} {
		if !link.isHost(offset) {
			return peeringLink{}, fmt.Errorf("%s is the network or broadcast address of %s", linkIPv4(offset), link.network())
		}
	}
	return link, nil
}

// parseConnectIP reads the localConnectIP of a Kube-OVN peering, the remote address is unknown.
// The IPv4 address is preferred, the IPv6 one (fd00:169:254::/112) is used when it is alone. A family is
// marked as missing when it has no address, or an IPv6 address which is not the image of the IPv4 one.
func parseConnectIP(connectIP string) (peeringLink, bool) {
	var v4, v6 *peeringLink
	for part := range strings.SplitSeq(connectIP, ",") {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		offset, ok := linkOffset(prefix.Addr())
		if !ok {
			continue
		}
		bits := prefix.Bits()
		if prefix.Addr().Is6() {
			bits -= ipv6LinkPrefixOffset
		}
		if bits < minLinkPrefix || bits > maxLinkPrefix {
			continue
		}
		link := peeringLink{prefix: bits, local: offset, remote: -1}
		link.start = offset / link.size() * link.size()
		if prefix.Addr().Is4() && v4 == nil {
			v4 = &link
		} else if prefix.Addr().Is6() && v6 == nil {
			v6 = &link
		}
	}
	switch {
	case v4 != nil:
		v4.noIPv6 = v6 == nil || *v6 != *v4
		return *v4, true
	case v6 != nil:
		v6.noIPv4 = true
		return *v6, true
	default:
		return peeringLink{}, false
	}
}
