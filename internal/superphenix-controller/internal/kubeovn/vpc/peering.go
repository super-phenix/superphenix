package vpc

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/informers"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/utils"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	v1 "github.com/kubeovn/kube-ovn/pkg/apis/kubeovn/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// MaxPeerings is the maximum number of peerings of a VPC, as in GitOps and in the admission policy
const MaxPeerings = 16

// PeeringType distinguishes the peerings with a VPC of the same project from the other ones
type PeeringType string

const (
	// PeeringTypeInternal is a peering with a VPC of the same project in the same AZ, which is looked up
	PeeringTypeInternal PeeringType = "internal"
	// PeeringTypeExternal is a peering with any VPC given by its effective ID, which is never looked up
	PeeringTypeExternal PeeringType = "external"
)

var effectiveIDRegex = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// PeeringInput is a peering as requested through the API.
// No static route is added: the user routes the traffic towards the next hop of the link himself.
type PeeringInput struct {
	// Type is internal (a VPC of the same project in the same AZ) or external (any VPC, by its effective ID)
	Type PeeringType `json:"type" enums:"internal,external"`
	// VPC is the peer: its local or effective ID when internal, its effective ID (spx-<uuid>) when external
	VPC string `json:"vpc"`
	// Range overrides the /30 of the link (169.254.x.y/30), picked from a hash of the two VPCs by default.
	// The peer must set the same range. Mutually exclusive with LocalConnectIP/RemoteConnectIP
	Range string `json:"range,omitempty"`
	// LocalConnectIP overrides the address of this VPC (169.254.x.y/30), requires RemoteConnectIP. The peer must
	// set the mirrored addresses
	LocalConnectIP string `json:"localConnectIP,omitempty"`
	// RemoteConnectIP overrides the address of the peer (169.254.x.y), the other one of the /30 of LocalConnectIP
	RemoteConnectIP string `json:"remoteConnectIP,omitempty"`
	// Reciprocal also declares the peering on the peer VPC, internal peerings only
	Reciprocal bool `json:"reciprocal,omitempty"`
}

// plannedPeering is a validated peering
type plannedPeering struct {
	input  PeeringInput
	peerID string
	link   peeringLink
	// connectIP is the localConnectIP to write, as it was when the peering is unchanged
	connectIP string
}

func (p plannedPeering) kubeOvn() *v1.VpcPeering {
	return &v1.VpcPeering{RemoteVpc: p.peerID, LocalConnectIP: p.connectIP}
}

// reciprocal returns the peering to declare on the peer, as seen from the peer
func (p plannedPeering) reciprocal(selfID string) *v1.VpcPeering {
	return &v1.VpcPeering{RemoteVpc: selfID, LocalConnectIP: p.link.mirror().connectIP()}
}

// peerIndex indexes the VPCs of a project in the AZ
type peerIndex struct {
	byEID     map[string]*v1.Vpc
	byLocalID map[string]*v1.Vpc
}

func newPeerIndex(vpcs []*v1.Vpc) peerIndex {
	idx := peerIndex{byEID: map[string]*v1.Vpc{}, byLocalID: map[string]*v1.Vpc{}}
	for _, vpc := range vpcs {
		idx.byEID[vpc.Name] = vpc
		if localID := vpc.Labels[spxId.SpxLabelResourceLocalID]; localID != "" {
			idx.byLocalID[localID] = vpc
		}
	}
	return idx
}

// resolve finds a VPC of the project by effective or local ID
func (idx peerIndex) resolve(ref string) (*v1.Vpc, bool) {
	if vpc, ok := idx.byEID[ref]; ok {
		return vpc, true
	}
	vpc, ok := idx.byLocalID[ref]
	return vpc, ok
}

// projectVPCs indexes the VPCs of the project known by the informer, only those of this AZ exist there
func projectVPCs(namespace string) peerIndex {
	vpcs := make([]*v1.Vpc, 0)
	if watcher, ok := informers.WatcherSet[informers.VPC]; ok && watcher.Indexer != nil {
		for _, item := range watcher.List() {
			u, ok := item.(*unstructured.Unstructured)
			if !ok || u.GetLabels()[spxId.SpxLabelProjectID] != namespace {
				continue
			}
			var vpc v1.Vpc
			if err := utils.UnstructuredToStruct(u, &vpc); err != nil {
				continue
			}
			vpcs = append(vpcs, &vpc)
		}
	}
	return newPeerIndex(vpcs)
}

func isEffectiveID(ref string) bool {
	prefix := spxId.FrameworkPrefix() + "-"
	return strings.HasPrefix(ref, prefix) && effectiveIDRegex.MatchString(strings.TrimPrefix(ref, prefix))
}

func findPeering(vpc *v1.Vpc, remoteVpc string) *v1.VpcPeering {
	for _, peering := range vpc.Spec.VpcPeerings {
		if peering != nil && peering.RemoteVpc == remoteVpc {
			return peering
		}
	}
	return nil
}

// computeLink picks the link of a peering: explicit addresses, an explicit /30, or the /30 of the hash
func computeLink(selfID, peerID string, in PeeringInput) (peeringLink, error) {
	hasAddresses := in.LocalConnectIP != "" || in.RemoteConnectIP != ""
	switch {
	case in.Range != "" && hasAddresses:
		return peeringLink{}, fmt.Errorf("range and localConnectIP/remoteConnectIP are mutually exclusive")
	case hasAddresses:
		if in.LocalConnectIP == "" {
			return peeringLink{}, fmt.Errorf("localConnectIP is required with remoteConnectIP")
		}
		if in.RemoteConnectIP == "" {
			return peeringLink{}, fmt.Errorf("remoteConnectIP is required with localConnectIP")
		}
		return parseLinkAddresses(in.LocalConnectIP, in.RemoteConnectIP)
	case in.Range != "":
		start, err := parseLinkRange(in.Range)
		if err != nil {
			return peeringLink{}, err
		}
		return rankedLink(start, defaultLinkPrefix, isFirst(selfID, peerID)), nil
	default:
		return defaultLink(selfID, peerID), nil
	}
}

// consistentLinks reports whether two sides of a peering describe the same link: each side must expect the
// address of the other one, when it is known, and they must have an address family in common
func consistentLinks(ours, theirs peeringLink) bool {
	hasIPv4, hasIPv6 := !ours.noIPv4 && !theirs.noIPv4, !ours.noIPv6 && !theirs.noIPv6
	return ours.sameNetwork(theirs) && ours.local != theirs.local && (hasIPv4 || hasIPv6) &&
		(ours.remote < 0 || ours.remote == theirs.local) &&
		(theirs.remote < 0 || theirs.remote == ours.local)
}

// planLink returns the link of a requested peering, with its localConnectIP. A peering sent back as it is shown in the
// view of self is kept as it is: its link may not be one that the API can set (larger than a /30, single family).
func planLink(self *v1.Vpc, peerID string, in PeeringInput, project peerIndex) (peeringLink, string, error) {
	if existing := findPeering(self, peerID); existing != nil && !in.Reciprocal {
		shown := peeringView(self.Name, existing, project)
		unchanged := in.Range == shown.Range && in.LocalConnectIP == shown.LocalConnectIP && in.RemoteConnectIP == shown.RemoteConnectIP
		if link, ok := parseConnectIP(existing.LocalConnectIP); ok && unchanged {
			return link, existing.LocalConnectIP, nil
		}
	}
	link, err := computeLink(self.Name, peerID, in)
	return link, link.connectIP(), err
}

// planPeerings validates the peerings requested for self against the VPCs of the project.
//
// Checks shared with GitOps: count, self-peering, duplicates, IDs of the subnets of the VPC, format of the
// overrides, overlaps between the peerings of the VPC. Internal peerings are also checked against the peer, which
// must exist in the project and the AZ; external peerings are never looked up, so nothing is disclosed about other
// projects. Declaring a peering is harmless on its own: OVN only connects two routers when each one names the other.
func planPeerings(self *v1.Vpc, inputs []PeeringInput, project peerIndex, subnetIDs []string) ([]plannedPeering, error) {
	if len(inputs) > MaxPeerings {
		return nil, validationErrorf("%d peerings requested, at most %d are allowed", len(inputs), MaxPeerings)
	}

	planned := make([]plannedPeering, 0, len(inputs))
	seen := map[string]bool{}
	for i, in := range inputs {
		in.VPC, in.Range = strings.TrimSpace(in.VPC), strings.TrimSpace(in.Range)
		in.LocalConnectIP, in.RemoteConnectIP = strings.TrimSpace(in.LocalConnectIP), strings.TrimSpace(in.RemoteConnectIP)
		if in.VPC == "" {
			return nil, validationErrorf("peerings[%d].vpc is required", i)
		}

		var peerID string
		switch in.Type {
		case PeeringTypeInternal:
			peer, ok := project.resolve(in.VPC)
			if !ok {
				return nil, validationErrorf("peerings[%d]: VPC %q not found in this project in this AZ", i, in.VPC)
			}
			peerID = peer.Name
		case PeeringTypeExternal:
			if !isEffectiveID(in.VPC) {
				return nil, validationErrorf("peerings[%d].vpc: %q must be the ID of a VPC (%s-<uuid>)", i, in.VPC, spxId.FrameworkPrefix())
			}
			if _, ok := project.byEID[in.VPC]; ok {
				return nil, validationErrorf("peerings[%d]: VPC %s belongs to this project, use an internal peering", i, in.VPC)
			}
			if in.Reciprocal {
				return nil, validationErrorf("peerings[%d]: reciprocal is only available for internal peerings", i)
			}
			peerID = in.VPC
		default:
			return nil, validationErrorf("peerings[%d].type must be %q or %q", i, PeeringTypeInternal, PeeringTypeExternal)
		}

		if peerID == self.Name {
			return nil, validationErrorf("peerings[%d]: a VPC cannot peer with itself", i)
		}
		// Kube-OVN names the router ports <vpc>-<peer> and <vpc>-<subnet>: the peering would replace the gateway
		if slices.Contains(subnetIDs, peerID) {
			return nil, validationErrorf("peerings[%d]: %s is the ID of a subnet of this VPC, not of a VPC", i, in.VPC)
		}
		if seen[peerID] {
			return nil, validationErrorf("peerings[%d]: VPC %s is already peered", i, in.VPC)
		}
		seen[peerID] = true

		link, connectIP, err := planLink(self, peerID, in, project)
		if err != nil {
			return nil, validationErrorf("peerings[%d]: %v", i, err)
		}
		for _, other := range planned {
			if link.overlaps(other.link) {
				return nil, validationErrorf("peerings: the links with %s (%s) and %s (%s) overlap, set range or localConnectIP/remoteConnectIP on one of them",
					other.input.VPC, other.link.network(), in.VPC, link.network())
			}
		}
		planned = append(planned, plannedPeering{input: in, peerID: peerID, link: link, connectIP: connectIP})
	}

	// Check the internal peerings that change against their peer, unchanged ones are left alone so that a
	// change on the peer does not block unrelated updates of this VPC
	for i, p := range planned {
		if p.input.Type != PeeringTypeInternal {
			continue
		}
		if existing := findPeering(self, p.peerID); existing != nil && !p.input.Reciprocal {
			if current, ok := parseConnectIP(existing.LocalConnectIP); ok && current == p.link {
				continue
			}
		}
		if err := checkAgainstPeer(self.Name, p, project.byEID[p.peerID]); err != nil {
			return nil, validationErrorf("peerings[%d]: %v", i, err)
		}
	}

	return planned, nil
}

// checkAgainstPeer checks an internal peering against the declarations of the peer
func checkAgainstPeer(selfID string, p plannedPeering, peer *v1.Vpc) error {
	if declared := findPeering(peer, selfID); declared != nil {
		theirs, ok := parseConnectIP(declared.LocalConnectIP)
		if !ok {
			return fmt.Errorf("VPC %s declares this peering with an invalid address %q", p.input.VPC, declared.LocalConnectIP)
		}
		if !consistentLinks(p.link, theirs) {
			return fmt.Errorf("VPC %s already declares this peering with %s: %s", p.input.VPC, theirs.localIPv4(), mirrorHint(theirs))
		}
		// Both sides agree, there is nothing to declare on the peer
		return nil
	}

	// The peer does not declare this peering yet: the link must fit among its other peerings
	mirror := p.link.mirror()
	for _, other := range peer.Spec.VpcPeerings {
		if other == nil {
			continue
		}
		if theirs, ok := parseConnectIP(other.LocalConnectIP); ok && theirs.overlaps(mirror) {
			return fmt.Errorf("the link %s overlaps the peering of VPC %s with %s (%s), set range or localConnectIP/remoteConnectIP",
				p.link.network(), p.input.VPC, other.RemoteVpc, theirs.network())
		}
	}

	if p.input.Reciprocal {
		if len(peer.Spec.VpcPeerings) >= MaxPeerings {
			return fmt.Errorf("VPC %s already has %d peerings, the peering cannot be declared on it", p.input.VPC, MaxPeerings)
		}
		if err := utils.IsEditAllowed(peer.Labels); err != nil {
			return fmt.Errorf("the peering cannot be declared on VPC %s: %v", p.input.VPC, err)
		}
	}
	return nil
}

// mirrorHint tells how to match the link declared by the peer
func mirrorHint(theirs peeringLink) string {
	if theirs.remote >= 0 {
		return fmt.Sprintf("set localConnectIP %s/%d and remoteConnectIP %s", linkIPv4(theirs.remote), theirs.prefix, linkIPv4(theirs.local))
	}
	return fmt.Sprintf("only GitOps can match a /%d, change it to a /%d on that VPC", theirs.prefix, defaultLinkPrefix)
}

// setPeerings replaces the peerings of a VPC with the planned ones
func setPeerings(vpc *v1.Vpc, planned []plannedPeering) {
	vpc.Spec.VpcPeerings = nil
	for _, p := range planned {
		vpc.Spec.VpcPeerings = append(vpc.Spec.VpcPeerings, p.kubeOvn())
	}
}

// removePeering removes the peering of a VPC with remoteVpc, keeping its other peerings
func removePeering(vpc *v1.Vpc, remoteVpc string) {
	vpc.Spec.VpcPeerings = slices.DeleteFunc(vpc.Spec.VpcPeerings, func(p *v1.VpcPeering) bool {
		return p != nil && p.RemoteVpc == remoteVpc
	})
}

// peeringLinks returns the links of the peerings of a VPC
func peeringLinks(vpc *v1.Vpc) []peeringLink {
	links := make([]peeringLink, 0, len(vpc.Spec.VpcPeerings))
	for _, p := range vpc.Spec.VpcPeerings {
		if p == nil {
			continue
		}
		if link, ok := parseConnectIP(p.LocalConnectIP); ok {
			links = append(links, link)
		}
	}
	return links
}

// isPeeringNextHop reports whether nextHop is the address of a peer on one of the links, in the family of the route
func isPeeringNextHop(links []peeringLink, nextHop, routeCIDR string) bool {
	ip, err := netip.ParseAddr(nextHop)
	if err != nil {
		return false
	}
	route, err := netip.ParsePrefix(routeCIDR)
	if err != nil || route.Addr().Is4() != ip.Unmap().Is4() {
		return false
	}
	for _, link := range links {
		if link.isNextHop(ip) {
			return true
		}
	}
	return false
}
