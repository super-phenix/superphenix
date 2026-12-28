package vpc

import (
	"slices"
	"strings"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/models/view"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/utils"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	v1 "github.com/kubeovn/kube-ovn/pkg/apis/kubeovn/v1"
)

// Statuses of a peering
const (
	PeeringStatusEstablished  = "Established"
	PeeringStatusPending      = "Pending"
	PeeringStatusMismatch     = "Mismatch"
	PeeringStatusPeerNotFound = "PeerNotFound"
	PeeringStatusUnknown      = "Unknown"
)

// peeringViews presents the peerings of a VPC, with their status for the internal ones
func peeringViews(self *v1.Vpc, project peerIndex) []view.VPCPeering {
	stored := storedPeerings(self)
	views := make([]view.VPCPeering, 0, len(self.Spec.VpcPeerings))
	for _, p := range self.Spec.VpcPeerings {
		if p != nil {
			views = append(views, peeringView(self.Name, p, stored[p.RemoteVpc], project))
		}
	}
	return views
}

func peeringView(selfID string, p *v1.VpcPeering, stored storedPeering, project peerIndex) view.VPCPeering {
	peer, inProject := project.byEID[p.RemoteVpc]
	peeringType := stored.Type
	if peeringType == "" {
		peeringType = PeeringTypeExternal
		if inProject {
			peeringType = PeeringTypeInternal
		}
	}

	v := view.VPCPeering{Type: string(peeringType), VPC: p.RemoteVpc}
	if inProject {
		v.LocalID = peer.Labels[spxId.SpxLabelResourceLocalID]
	}

	link, ok := declaredLink(p, stored)
	if !ok {
		v.Link.LocalIPv4 = p.LocalConnectIP
		v.Status = PeeringStatusUnknown
		return v
	}

	var theirs *peeringLink
	switch {
	case peeringType == PeeringTypeExternal:
		v.Status = PeeringStatusUnknown
	case !inProject:
		v.Status = PeeringStatusPeerNotFound
	default:
		v.Status, theirs = peeringStatus(selfID, link, peer)
	}
	if link.remote < 0 && theirs != nil {
		link.remote = theirs.local
	}

	if !stored.hasOverrides() {
		stored = deduceOverrides(selfID, p.RemoteVpc, link)
	}
	v.Range, v.LocalConnectIP, v.RemoteConnectIP = stored.Range, stored.LocalConnectIP, stored.RemoteConnectIP
	v.Link = linkView(link, theirs)
	return v
}

// peeringStatus compares our side of a peering with the one of the peer, whose link is returned when they match
func peeringStatus(selfID string, ours peeringLink, peer *v1.Vpc) (string, *peeringLink) {
	declared := findPeering(peer, selfID)
	if declared == nil {
		return PeeringStatusPending, nil
	}
	theirs, ok := declaredLink(declared, storedPeerings(peer)[selfID])
	if !ok || !consistentLinks(ours, theirs) {
		return PeeringStatusMismatch, nil
	}
	return PeeringStatusEstablished, &theirs
}

// deduceOverrides returns the overrides to declare to get a link, none for the default one
func deduceOverrides(selfID, peerID string, link peeringLink) storedPeering {
	def := defaultLink(selfID, peerID)
	ranked := rankedLink(link.start, link.prefix, isFirst(selfID, peerID))
	var overrides storedPeering
	switch {
	case link.sameNetwork(def) && link.local == def.local:
	case link.prefix == defaultLinkPrefix && link.local == ranked.local:
		overrides.Range = link.network()
	default:
		overrides.LocalConnectIP = link.localIPv4()
		if link.remote >= 0 {
			overrides.RemoteConnectIP = linkIPv4(link.remote)
		}
	}
	return overrides
}

// linkView presents our side of a link. A next hop needs its family on both sides, when the one of the peer is known.
func linkView(ours peeringLink, theirs *peeringLink) view.PeeringLink {
	var v view.PeeringLink
	if !ours.noIPv4 {
		v.LocalIPv4 = ours.localIPv4()
		if ours.remote >= 0 && (theirs == nil || !theirs.noIPv4) {
			v.NextHopIPv4 = linkIPv4(ours.remote)
		}
	}
	if !ours.noIPv6 {
		v.LocalIPv6 = ours.localIPv6()
		if ours.remote >= 0 && (theirs == nil || !theirs.noIPv6) {
			v.NextHopIPv6 = linkIPv6(ours.remote)
		}
	}
	return v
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
