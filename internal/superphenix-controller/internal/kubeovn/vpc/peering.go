package vpc

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/informers"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/models/view"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/utils"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	v1 "github.com/kubeovn/kube-ovn/pkg/apis/kubeovn/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	// MaxPeerings is the maximum number of peerings of a VPC, as in GitOps and in the admission policy
	MaxPeerings = 16
	// PeeringsAnnotation stores the peerings as declared through the API (type and overrides), which
	// cannot be recovered from the Kube-OVN spec alone
	PeeringsAnnotation = spxId.SpxLabelPrefix + "vpcPeerings"
)

// PeeringType distinguishes the peerings with a VPC of the same project from the other ones
type PeeringType string

const (
	// PeeringTypeInternal is a peering with a VPC of the same project in the same AZ, which is looked up
	PeeringTypeInternal PeeringType = "internal"
	// PeeringTypeExternal is a peering with any VPC given by its effective ID, which is never looked up
	PeeringTypeExternal PeeringType = "external"
)

// Statuses of a peering
const (
	PeeringStatusEstablished  = "Established"
	PeeringStatusPending      = "Pending"
	PeeringStatusMismatch     = "Mismatch"
	PeeringStatusPeerNotFound = "PeerNotFound"
	PeeringStatusUnknown      = "Unknown"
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
	// LocalConnectIP overrides the address of this VPC (169.254.x.y/z, z between 16 and 30), requires
	// RemoteConnectIP. The peer must set the mirrored addresses
	LocalConnectIP string `json:"localConnectIP,omitempty"`
	// RemoteConnectIP overrides the address of the peer (169.254.x.y), in the network of LocalConnectIP
	RemoteConnectIP string `json:"remoteConnectIP,omitempty"`
	// Reciprocal also declares the peering on the peer VPC, internal peerings only
	Reciprocal bool `json:"reciprocal,omitempty"`
}

// storedPeering is a peering as kept in the PeeringsAnnotation
type storedPeering struct {
	RemoteVpc       string      `json:"remoteVpc"`
	Type            PeeringType `json:"type"`
	Range           string      `json:"range,omitempty"`
	LocalConnectIP  string      `json:"localConnectIP,omitempty"`
	RemoteConnectIP string      `json:"remoteConnectIP,omitempty"`
}

// plannedPeering is a validated peering
type plannedPeering struct {
	input  PeeringInput
	peerID string
	link   peeringLink
}

func (p plannedPeering) kubeOvn() *v1.VpcPeering {
	return &v1.VpcPeering{RemoteVpc: p.peerID, LocalConnectIP: p.link.connectIP()}
}

func (p plannedPeering) stored() storedPeering {
	return storedPeering{
		RemoteVpc:       p.peerID,
		Type:            p.input.Type,
		Range:           p.input.Range,
		LocalConnectIP:  p.input.LocalConnectIP,
		RemoteConnectIP: p.input.RemoteConnectIP,
	}
}

// reciprocal returns the peering to declare on the peer, as seen from the peer
func (p plannedPeering) reciprocal(selfID string) (*v1.VpcPeering, storedPeering) {
	mirror := p.link.mirror()
	stored := storedPeering{RemoteVpc: selfID, Type: PeeringTypeInternal, Range: p.input.Range}
	if p.input.LocalConnectIP != "" {
		stored.LocalConnectIP = mirror.localIPv4()
		stored.RemoteConnectIP = linkIPv4(mirror.remote)
	}
	return &v1.VpcPeering{RemoteVpc: selfID, LocalConnectIP: mirror.connectIP()}, stored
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

func storedPeerings(vpc *v1.Vpc) map[string]storedPeering {
	result := map[string]storedPeering{}
	raw := vpc.Annotations[PeeringsAnnotation]
	if raw == "" {
		return result
	}
	var list []storedPeering
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return result
	}
	for _, p := range list {
		result[p.RemoteVpc] = p
	}
	return result
}

func setStoredPeerings(vpc *v1.Vpc, list []storedPeering) error {
	if len(list) == 0 {
		delete(vpc.Annotations, PeeringsAnnotation)
		return nil
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if vpc.Annotations == nil {
		vpc.Annotations = map[string]string{}
	}
	vpc.Annotations[PeeringsAnnotation] = string(raw)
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

// declaredLink reads the link of a peering declared by a VPC. The address of the peer is not in the Kube-OVN
// spec: it comes from the overrides stored by the API, or from the network of a /30. It is unknown otherwise.
func declaredLink(peering *v1.VpcPeering, stored storedPeering) (peeringLink, bool) {
	link, ok := parseConnectIP(peering.LocalConnectIP)
	if !ok {
		return link, false
	}
	link.remote = link.otherHost()
	if addr, err := netip.ParseAddr(strings.TrimSpace(stored.RemoteConnectIP)); err == nil {
		// Ignore an override which does not fit the spec, which has been changed outside of the API
		if remote, ok := linkOffset(addr); ok && link.isHost(remote) && remote != link.local {
			link.remote = remote
		}
	}
	return link, true
}

// planPeerings validates the peerings requested for self against the VPCs of the project.
//
// Checks shared with GitOps: count, self-peering, duplicates, format of the overrides, overlaps between the
// peerings of the VPC. Internal peerings are also checked against the peer, which must exist in the project
// and the AZ; external peerings are never looked up, so nothing is disclosed about other projects.
func planPeerings(self *v1.Vpc, inputs []PeeringInput, project peerIndex) ([]plannedPeering, error) {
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
				return nil, validationErrorf("peerings[%d].vpc: %q must be the effective ID of a VPC (%s-<uuid>)", i, in.VPC, spxId.FrameworkPrefix())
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
		if seen[peerID] {
			return nil, validationErrorf("peerings[%d]: VPC %s is already peered", i, in.VPC)
		}
		seen[peerID] = true

		link, err := computeLink(self.Name, peerID, in)
		if err != nil {
			return nil, validationErrorf("peerings[%d]: %v", i, err)
		}
		for _, other := range planned {
			if link.overlaps(other.link) {
				return nil, validationErrorf("peerings: the links with %s (%s) and %s (%s) overlap, set range or localConnectIP/remoteConnectIP on one of them",
					other.input.VPC, other.link.network(), in.VPC, link.network())
			}
		}
		planned = append(planned, plannedPeering{input: in, peerID: peerID, link: link})
	}

	// Check the internal peerings that change against their peer, unchanged ones are left alone so that a
	// change on the peer does not block unrelated updates of this VPC
	for i, p := range planned {
		if p.input.Type != PeeringTypeInternal {
			continue
		}
		if existing := findPeering(self, p.peerID); existing != nil && !p.input.Reciprocal {
			current, ok := declaredLink(existing, storedPeerings(self)[p.peerID])
			if ok && current == p.link {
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
		theirs, ok := declaredLink(declared, storedPeerings(peer)[selfID])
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
	return fmt.Sprintf("set localConnectIP to another address of %s and remoteConnectIP %s", theirs.network(), linkIPv4(theirs.local))
}

// applyPeerings writes the planned peerings on the VPC (spec and annotation)
func applyPeerings(vpc *v1.Vpc, planned []plannedPeering) error {
	peerings := make([]*v1.VpcPeering, 0, len(planned))
	stored := make([]storedPeering, 0, len(planned))
	for _, p := range planned {
		peerings = append(peerings, p.kubeOvn())
		stored = append(stored, p.stored())
	}
	if len(peerings) == 0 {
		peerings = nil
	}
	vpc.Spec.VpcPeerings = peerings
	return setStoredPeerings(vpc, stored)
}

// addPeering declares a peering on a VPC, keeping its other peerings
func addPeering(vpc *v1.Vpc, peering *v1.VpcPeering, stored storedPeering) error {
	if findPeering(vpc, peering.RemoteVpc) != nil {
		return nil
	}
	list := orderedStoredPeerings(vpc)
	vpc.Spec.VpcPeerings = append(vpc.Spec.VpcPeerings, peering)
	return setStoredPeerings(vpc, append(list, stored))
}

// removePeering removes the peering of a VPC with remoteVpc, keeping its other peerings
func removePeering(vpc *v1.Vpc, remoteVpc string) error {
	vpc.Spec.VpcPeerings = slices.DeleteFunc(vpc.Spec.VpcPeerings, func(p *v1.VpcPeering) bool {
		return p != nil && p.RemoteVpc == remoteVpc
	})
	return setStoredPeerings(vpc, orderedStoredPeerings(vpc))
}

// orderedStoredPeerings returns the stored peerings that are still in the spec, in the same order
func orderedStoredPeerings(vpc *v1.Vpc) []storedPeering {
	stored := storedPeerings(vpc)
	list := make([]storedPeering, 0, len(vpc.Spec.VpcPeerings)+1)
	for _, p := range vpc.Spec.VpcPeerings {
		if p == nil {
			continue
		}
		if s, ok := stored[p.RemoteVpc]; ok {
			list = append(list, s)
		}
	}
	return list
}

// peeringLinks returns the links of the peerings of a VPC
func peeringLinks(vpc *v1.Vpc) []peeringLink {
	stored := storedPeerings(vpc)
	links := make([]peeringLink, 0, len(vpc.Spec.VpcPeerings))
	for _, p := range vpc.Spec.VpcPeerings {
		if p == nil {
			continue
		}
		if link, ok := declaredLink(p, stored[p.RemoteVpc]); ok {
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

// peeringViews presents the peerings of a VPC, with their status for the internal ones
func peeringViews(self *v1.Vpc, project peerIndex) []view.VPCPeering {
	stored := storedPeerings(self)
	views := make([]view.VPCPeering, 0, len(self.Spec.VpcPeerings))
	for _, p := range self.Spec.VpcPeerings {
		if p == nil {
			continue
		}
		peer, inProject := project.byEID[p.RemoteVpc]
		s, hasStored := stored[p.RemoteVpc]

		peeringType := PeeringTypeExternal
		if hasStored && s.Type != "" {
			peeringType = s.Type
		} else if inProject {
			peeringType = PeeringTypeInternal
		}

		v := view.VPCPeering{Type: string(peeringType), VPC: p.RemoteVpc}
		if inProject {
			v.LocalID = peer.Labels[spxId.SpxLabelResourceLocalID]
		}

		link, ok := declaredLink(p, s)
		if !ok {
			v.Link.LocalIPv4 = p.LocalConnectIP
			v.Status = PeeringStatusUnknown
			views = append(views, v)
			continue
		}

		// Overrides, as declared or deduced from the link
		if hasStored {
			v.Range, v.LocalConnectIP, v.RemoteConnectIP = s.Range, s.LocalConnectIP, s.RemoteConnectIP
		}

		// Status, internal peerings only
		var theirs *peeringLink
		switch {
		case peeringType == PeeringTypeExternal:
			v.Status = PeeringStatusUnknown
		case !inProject:
			v.Status = PeeringStatusPeerNotFound
		default:
			declared := findPeering(peer, self.Name)
			if declared == nil {
				v.Status = PeeringStatusPending
				break
			}
			if l, ok := declaredLink(declared, storedPeerings(peer)[self.Name]); ok && consistentLinks(link, l) {
				v.Status = PeeringStatusEstablished
				theirs = &l
			} else {
				v.Status = PeeringStatusMismatch
			}
		}
		if link.remote < 0 && theirs != nil {
			link.remote = theirs.local
		}

		if !hasStored {
			def := defaultLink(self.Name, p.RemoteVpc)
			ranked := rankedLink(link.start, link.prefix, isFirst(self.Name, p.RemoteVpc))
			switch {
			case link.sameNetwork(def) && link.local == def.local:
			case link.prefix == defaultLinkPrefix && link.local == ranked.local:
				v.Range = link.network()
			default:
				v.LocalConnectIP = link.localIPv4()
				if link.remote >= 0 {
					v.RemoteConnectIP = linkIPv4(link.remote)
				}
			}
		}

		// The next hops need the family on both sides, when the declaration of the peer is known
		if !link.noIPv4 {
			v.Link.LocalIPv4 = link.localIPv4()
			if link.remote >= 0 && (theirs == nil || !theirs.noIPv4) {
				v.Link.NextHopIPv4 = linkIPv4(link.remote)
			}
		}
		if !link.noIPv6 {
			v.Link.LocalIPv6 = link.localIPv6()
			if link.remote >= 0 && (theirs == nil || !theirs.noIPv6) {
				v.Link.NextHopIPv6 = linkIPv6(link.remote)
			}
		}
		views = append(views, v)
	}
	return views
}

// peeringCandidates lists the VPCs of the project in the AZ that self can peer internally with
func peeringCandidates(self *v1.Vpc, project peerIndex) []view.PeeringCandidate {
	candidates := make([]view.PeeringCandidate, 0)
	for eid, vpc := range project.byEID {
		if eid == self.Name {
			continue
		}
		declares := findPeering(vpc, self.Name) != nil
		candidates = append(candidates, view.PeeringCandidate{
			EId:               eid,
			ID:                vpc.Labels[spxId.SpxLabelResourceLocalID],
			ProductName:       vpc.Labels[spxId.SpxLabelResourceName],
			Gitops:            vpc.Labels[spxId.SpxLabelGitops],
			Peered:            findPeering(self, eid) != nil,
			DeclaresPeering:   declares,
			ReciprocalAllowed: !declares && utils.IsEditAllowed(vpc.Labels) == nil && len(vpc.Spec.VpcPeerings) < MaxPeerings,
		})
	}
	slices.SortFunc(candidates, func(a, b view.PeeringCandidate) int {
		return strings.Compare(a.EId, b.EId)
	})
	return candidates
}
