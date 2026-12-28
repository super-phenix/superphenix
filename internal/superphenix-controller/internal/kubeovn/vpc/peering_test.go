package vpc

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/models/view"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	v1 "github.com/kubeovn/kube-ovn/pkg/apis/kubeovn/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	testProject = "spx-4f7f2c1e-8a3b-4d6e-9f10-112233445566"
	// Effective IDs of the VPCs alpha, beta, gamma and delta of project 4f7f2c1e-8a3b-4d6e-9f10-112233445566
	alphaEID = "spx-b41ba11d-2499-5234-a018-5aebc1bf028d"
	betaEID  = "spx-71137601-a299-5fe9-95b5-504ae84abc1c"
	gammaEID = "spx-870727f8-0dd1-575a-a645-3d26c2c5746d"
	deltaEID = "spx-6a0b8c79-31ff-553f-b8b5-72bd20386188"
)

func testVPC(eid, localID string, peerings ...*v1.VpcPeering) *v1.Vpc {
	return &v1.Vpc{
		ObjectMeta: metav1.ObjectMeta{Name: eid, Labels: map[string]string{
			spxId.SpxLabelProjectID:       testProject,
			spxId.SpxLabelResourceLocalID: localID,
		}},
		Spec: v1.VpcSpec{VpcPeerings: peerings},
	}
}

func peering(remote, connectIP string) *v1.VpcPeering {
	return &v1.VpcPeering{RemoteVpc: remote, LocalConnectIP: connectIP}
}

// TestDefaultLinkMatchesGitOps checks the links against the output of the sfs-iaas chart, rendered with
// projectID 4f7f2c1e-8a3b-4d6e-9f10-112233445566 and a VPC "alpha" peered with each remote VPC
// (helm template -s templates/network/vpcs.yaml). Both must stay identical so that GitOps and API VPCs can peer.
func TestDefaultLinkMatchesGitOps(t *testing.T) {
	tests := []struct {
		remote string
		input  PeeringInput
		want   string
	}{
		{remote: betaEID, want: "169.254.6.174/30,fd00:169:254::6ae/126"},
		{remote: gammaEID, want: "169.254.186.6/30,fd00:169:254::ba06/126"},
		{remote: deltaEID, want: "169.254.103.158/30,fd00:169:254::679e/126"},
		{remote: "spx-0b9d5a8e-1c2d-4e3f-8a9b-abcdefabcdef", want: "169.254.252.26/30,fd00:169:254::fc1a/126"},
		{remote: "spx-ffffffff-1c2d-4e3f-8a9b-abcdefabcdef", want: "169.254.73.141/30,fd00:169:254::498d/126"},
		// Hashes right below and right on the metadata /24, which is skipped
		{remote: "spx-0000003e-0000-4000-8000-000000000000", want: "169.254.168.142/30,fd00:169:254::a88e/126"},
		{remote: "spx-0000012f-0000-4000-8000-000000000000", want: "169.254.170.170/30,fd00:169:254::aaaa/126"},
		// Overrides
		{remote: "spx-11111111-2222-4333-8444-555555555555", input: PeeringInput{Range: "169.254.10.0/30"},
			want: "169.254.10.2/30,fd00:169:254::a02/126"},
		{remote: "spx-22222222-2222-4333-8444-555555555555", input: PeeringInput{LocalConnectIP: "169.254.20.10/24", RemoteConnectIP: "169.254.20.20"},
			want: "169.254.20.10/24,fd00:169:254::140a/120"},
	}
	for _, tt := range tests {
		t.Run(tt.remote, func(t *testing.T) {
			link, err := computeLink(alphaEID, tt.remote, tt.input)
			if err != nil {
				t.Fatalf("computeLink() error = %v", err)
			}
			if got := link.connectIP(); got != tt.want {
				t.Errorf("connectIP() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestDefaultLinkIsSymmetric(t *testing.T) {
	for _, remote := range []string{betaEID, gammaEID, deltaEID} {
		ours, theirs := defaultLink(alphaEID, remote), defaultLink(remote, alphaEID)
		if !consistentLinks(ours, theirs) || ours.mirror() != theirs {
			t.Errorf("links of %s and %s do not match: %+v %+v", alphaEID, remote, ours, theirs)
		}
	}
}

func TestDefaultLinkAvoidsReservedRanges(t *testing.T) {
	for i := range 5000 {
		third := defaultLinkStart(alphaEID, fmt.Sprintf("spx-%08x-0000-4000-8000-000000000000", i)) / 256
		if third == 0 || third == 169 || third == 255 {
			t.Fatalf("picked the reserved /24 169.254.%d.0", third)
		}
	}
}

func TestComputeLinkErrors(t *testing.T) {
	tests := []struct {
		name  string
		input PeeringInput
		want  string
	}{
		{"range and addresses", PeeringInput{Range: "169.254.10.0/30", LocalConnectIP: "169.254.10.1/30"}, "mutually exclusive"},
		{"remote without local", PeeringInput{RemoteConnectIP: "169.254.10.2"}, "localConnectIP is required"},
		{"local without remote", PeeringInput{LocalConnectIP: "169.254.10.1/30"}, "remoteConnectIP is required"},
		{"range not a /30", PeeringInput{Range: "169.254.10.0/29"}, "must be a /30"},
		{"range outside 169.254", PeeringInput{Range: "10.0.0.0/30"}, "must be a /30"},
		{"range not aligned", PeeringInput{Range: "169.254.10.1/30"}, "network address"},
		{"local prefix too long", PeeringInput{LocalConnectIP: "169.254.10.1/31", RemoteConnectIP: "169.254.10.0"}, "prefix between"},
		{"local prefix too short", PeeringInput{LocalConnectIP: "169.254.10.1/15", RemoteConnectIP: "169.254.10.2"}, "prefix between"},
		{"local outside 169.254", PeeringInput{LocalConnectIP: "10.0.0.1/30", RemoteConnectIP: "169.254.10.2"}, "localConnectIP"},
		{"remote with prefix", PeeringInput{LocalConnectIP: "169.254.10.1/30", RemoteConnectIP: "169.254.10.2/30"}, "without prefix"},
		{"different networks", PeeringInput{LocalConnectIP: "169.254.10.1/30", RemoteConnectIP: "169.254.10.6"}, "same network"},
		{"same addresses", PeeringInput{LocalConnectIP: "169.254.10.1/30", RemoteConnectIP: "169.254.10.1"}, "same network"},
		{"network address", PeeringInput{LocalConnectIP: "169.254.10.0/24", RemoteConnectIP: "169.254.10.2"}, "network or broadcast"},
		{"broadcast address", PeeringInput{LocalConnectIP: "169.254.10.1/24", RemoteConnectIP: "169.254.10.255"}, "network or broadcast"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := computeLink(alphaEID, betaEID, tt.input)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("computeLink() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestPlanPeerings(t *testing.T) {
	gitops := testVPC(deltaEID, "delta")
	gitops.Labels[spxId.SpxLabelGitops] = "true"

	betaLink := defaultLink(alphaEID, betaEID)
	full := testVPC(gammaEID, "gamma")
	for i := range MaxPeerings {
		full.Spec.VpcPeerings = append(full.Spec.VpcPeerings, peering(fmt.Sprintf("spx-%08x-0000-4000-8000-000000000000", i), fmt.Sprintf("169.254.1.%d/30", i*4+1)))
	}

	external := "spx-0b9d5a8e-1c2d-4e3f-8a9b-abcdefabcdef"
	tooMany := make([]PeeringInput, MaxPeerings+1)
	for i := range tooMany {
		tooMany[i] = PeeringInput{Type: PeeringTypeExternal, VPC: fmt.Sprintf("spx-%08x-0000-4000-8000-000000000000", i)}
	}

	tests := []struct {
		name    string
		peers   []*v1.Vpc
		inputs  []PeeringInput
		wantErr string
	}{
		{name: "internal by local ID", peers: []*v1.Vpc{testVPC(betaEID, "beta")},
			inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: "beta"}}},
		{name: "internal by effective ID", peers: []*v1.Vpc{testVPC(betaEID, "beta")},
			inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: betaEID}}},
		{name: "internal not in the project", inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: betaEID}},
			wantErr: "not found in this project"},
		{name: "external is not looked up", inputs: []PeeringInput{{Type: PeeringTypeExternal, VPC: external}}},
		{name: "external by local ID", inputs: []PeeringInput{{Type: PeeringTypeExternal, VPC: "beta"}},
			wantErr: "must be the ID of a VPC"},
		{name: "external of the project", peers: []*v1.Vpc{testVPC(betaEID, "beta")},
			inputs: []PeeringInput{{Type: PeeringTypeExternal, VPC: betaEID}}, wantErr: "use an internal peering"},
		{name: "external reciprocal", inputs: []PeeringInput{{Type: PeeringTypeExternal, VPC: external, Reciprocal: true}},
			wantErr: "only available for internal"},
		{name: "unknown type", inputs: []PeeringInput{{Type: "other", VPC: external}}, wantErr: "type must be"},
		{name: "missing vpc", inputs: []PeeringInput{{Type: PeeringTypeExternal}}, wantErr: "vpc is required"},
		{name: "self", peers: []*v1.Vpc{testVPC(alphaEID, "alpha")},
			inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: "alpha"}}, wantErr: "itself"},
		{name: "duplicate", peers: []*v1.Vpc{testVPC(betaEID, "beta")},
			inputs:  []PeeringInput{{Type: PeeringTypeInternal, VPC: "beta"}, {Type: PeeringTypeInternal, VPC: betaEID}},
			wantErr: "already peered"},
		{name: "too many", inputs: tooMany, wantErr: "at most 16"},
		{name: "overlapping links", inputs: []PeeringInput{
			{Type: PeeringTypeExternal, VPC: external, Range: "169.254.10.0/30"},
			{Type: PeeringTypeExternal, VPC: "spx-ffffffff-1c2d-4e3f-8a9b-abcdefabcdef", LocalConnectIP: "169.254.10.1/24", RemoteConnectIP: "169.254.10.200"},
		}, wantErr: "overlap"},
		{name: "consistent with the peer", peers: []*v1.Vpc{testVPC(betaEID, "beta", peering(alphaEID, betaLink.mirror().connectIP()))},
			inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: "beta", Reciprocal: true}}},
		{name: "mismatch with the peer", peers: []*v1.Vpc{testVPC(betaEID, "beta", peering(alphaEID, "169.254.50.1/30"))},
			inputs:  []PeeringInput{{Type: PeeringTypeInternal, VPC: "beta"}},
			wantErr: "set localConnectIP 169.254.50.2/30 and remoteConnectIP 169.254.50.1"},
		{name: "matching the peer override", peers: []*v1.Vpc{testVPC(betaEID, "beta", peering(alphaEID, "169.254.50.1/30"))},
			inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: "beta", LocalConnectIP: "169.254.50.2/30", RemoteConnectIP: "169.254.50.1"}}},
		{name: "overlap with the other peerings of the peer",
			peers:   []*v1.Vpc{testVPC(betaEID, "beta", peering(external, betaLink.mirror().localIPv4()))},
			inputs:  []PeeringInput{{Type: PeeringTypeInternal, VPC: "beta"}},
			wantErr: "overlaps the peering of VPC beta"},
		{name: "reciprocal on a GitOps VPC", peers: []*v1.Vpc{gitops},
			inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: "delta", Reciprocal: true}}, wantErr: "gitops"},
		{name: "one-sided on a GitOps VPC", peers: []*v1.Vpc{gitops},
			inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: "delta"}}},
		{name: "reciprocal on a full VPC", peers: []*v1.Vpc{full},
			inputs: []PeeringInput{{Type: PeeringTypeInternal, VPC: "gamma", Reciprocal: true}}, wantErr: "already has 16 peerings"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			self := testVPC(alphaEID, "alpha")
			_, err := planPeerings(self, tt.inputs, newPeerIndex(append(tt.peers, self)), nil)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("planPeerings() error = %v", err)
				}
				return
			}
			var validationErr ValidationError
			if err == nil || !errors.As(err, &validationErr) || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("planPeerings() error = %v, want a validation error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestPlanPeeringsSkipsUnchangedInternal(t *testing.T) {
	// The peer declares a mismatching link, but the peering of self is unchanged: it must not block the update
	link := defaultLink(alphaEID, betaEID)
	self := testVPC(alphaEID, "alpha", peering(betaEID, link.connectIP()))
	peer := testVPC(betaEID, "beta", peering(alphaEID, "169.254.50.1/30"))
	if _, err := planPeerings(self, []PeeringInput{{Type: PeeringTypeInternal, VPC: "beta"}}, newPeerIndex([]*v1.Vpc{self, peer}), nil); err != nil {
		t.Fatalf("planPeerings() error = %v", err)
	}
}

func TestReciprocal(t *testing.T) {
	tests := []struct {
		name  string
		input PeeringInput
	}{
		{"default", PeeringInput{}},
		{"range", PeeringInput{Range: "169.254.10.0/30"}},
		{"addresses", PeeringInput{LocalConnectIP: "169.254.20.10/24", RemoteConnectIP: "169.254.20.20"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.Type, tt.input.VPC = PeeringTypeInternal, "beta"
			link, err := computeLink(alphaEID, betaEID, tt.input)
			if err != nil {
				t.Fatal(err)
			}
			p := plannedPeering{input: tt.input, peerID: betaEID, link: link}
			kubeOvn, stored := p.reciprocal(alphaEID)

			// The peer computes the same link from the stored overrides
			fromPeer, err := computeLink(betaEID, alphaEID, PeeringInput{Range: stored.Range, LocalConnectIP: stored.LocalConnectIP, RemoteConnectIP: stored.RemoteConnectIP})
			if err != nil {
				t.Fatal(err)
			}
			if fromPeer.connectIP() != kubeOvn.LocalConnectIP || fromPeer != link.mirror() {
				t.Errorf("reciprocal %s does not match the peer computation %s", kubeOvn.LocalConnectIP, fromPeer.connectIP())
			}
			theirs, _ := parseConnectIP(kubeOvn.LocalConnectIP)
			if !consistentLinks(link, theirs) {
				t.Errorf("reciprocal %s is not consistent with %s", kubeOvn.LocalConnectIP, link.connectIP())
			}

			peer := testVPC(betaEID, "beta", peering(gammaEID, "169.254.1.1/30"))
			if err := addPeering(peer, kubeOvn, stored); err != nil {
				t.Fatal(err)
			}
			if len(peer.Spec.VpcPeerings) != 2 || storedPeerings(peer)[alphaEID] != stored {
				t.Errorf("addPeering() did not keep the other peerings or store the overrides: %+v %v", peer.Spec.VpcPeerings, peer.Annotations)
			}
		})
	}
}

func TestPeeringViews(t *testing.T) {
	betaLink := defaultLink(alphaEID, betaEID)
	gammaLink := defaultLink(alphaEID, gammaEID)
	external := "spx-0b9d5a8e-1c2d-4e3f-8a9b-abcdefabcdef"
	missing := "spx-0000003e-0000-4000-8000-000000000000"

	self := testVPC(alphaEID, "alpha",
		peering(betaEID, betaLink.connectIP()),
		peering(gammaEID, gammaLink.connectIP()),
		peering(deltaEID, "169.254.10.2/30,fd00:169:254::a02/126"),
		peering(external, "169.254.20.10/24,fd00:169:254::140a/120"),
		peering(missing, "169.254.30.1/30,fd00:169:254::1e01/126"),
	)
	if err := setStoredPeerings(self, []storedPeering{
		{RemoteVpc: external, Type: PeeringTypeExternal, LocalConnectIP: "169.254.20.10/24", RemoteConnectIP: "169.254.20.20"},
		{RemoteVpc: missing, Type: PeeringTypeInternal, LocalConnectIP: "169.254.30.1/30", RemoteConnectIP: "169.254.30.2"},
	}); err != nil {
		t.Fatal(err)
	}
	project := newPeerIndex([]*v1.Vpc{
		self,
		testVPC(betaEID, "beta", peering(alphaEID, betaLink.mirror().connectIP())),
		testVPC(gammaEID, "gamma"),
		testVPC(deltaEID, "delta", peering(alphaEID, "169.254.10.5/30")),
	})

	want := []view.VPCPeering{
		{Type: "internal", VPC: betaEID, LocalID: "beta", Status: PeeringStatusEstablished, Link: view.PeeringLink{
			LocalIPv4: betaLink.localIPv4(), LocalIPv6: betaLink.localIPv6(),
			NextHopIPv4: linkIPv4(betaLink.remote), NextHopIPv6: linkIPv6(betaLink.remote)}},
		{Type: "internal", VPC: gammaEID, LocalID: "gamma", Status: PeeringStatusPending, Link: view.PeeringLink{
			LocalIPv4: gammaLink.localIPv4(), LocalIPv6: gammaLink.localIPv6(),
			NextHopIPv4: linkIPv4(gammaLink.remote), NextHopIPv6: linkIPv6(gammaLink.remote)}},
		// GitOps-like peering without annotation: the range override is deduced
		{Type: "internal", VPC: deltaEID, LocalID: "delta", Range: "169.254.10.0/30", Status: PeeringStatusMismatch, Link: view.PeeringLink{
			LocalIPv4: "169.254.10.2/30", LocalIPv6: "fd00:169:254::a02/126", NextHopIPv4: "169.254.10.1", NextHopIPv6: "fd00:169:254::a01"}},
		{Type: "external", VPC: external, LocalConnectIP: "169.254.20.10/24", RemoteConnectIP: "169.254.20.20", Status: PeeringStatusUnknown, Link: view.PeeringLink{
			LocalIPv4: "169.254.20.10/24", LocalIPv6: "fd00:169:254::140a/120", NextHopIPv4: "169.254.20.20", NextHopIPv6: "fd00:169:254::1414"}},
		{Type: "internal", VPC: missing, LocalConnectIP: "169.254.30.1/30", RemoteConnectIP: "169.254.30.2", Status: PeeringStatusPeerNotFound, Link: view.PeeringLink{
			LocalIPv4: "169.254.30.1/30", LocalIPv6: "fd00:169:254::1e01/126", NextHopIPv4: "169.254.30.2", NextHopIPv6: "fd00:169:254::1e02"}},
	}
	got := peeringViews(self, project)
	if len(got) != len(want) {
		t.Fatalf("peeringViews() returned %d peerings, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("peeringViews()[%d] =\n%+v\nwant\n%+v", i, got[i], want[i])
		}
	}
}

// TestPeeringViewsIgnoreStaleOverrides checks that the spec prevails when it does not match the annotation anymore,
// as after a change made without the API nor the chart
func TestPeeringViewsIgnoreStaleOverrides(t *testing.T) {
	def := defaultLink(alphaEID, betaEID)
	tests := []struct {
		name      string
		connectIP string
		stored    storedPeering
		want      view.VPCPeering
	}{
		{"back to the default link", def.connectIP(), storedPeering{Range: "169.254.10.0/30"}, view.VPCPeering{}},
		{"other range", "169.254.30.2/30", storedPeering{Range: "169.254.10.0/30"}, view.VPCPeering{Range: "169.254.30.0/30"}},
		{"other address", "169.254.20.4/29", storedPeering{LocalConnectIP: "169.254.20.1/29", RemoteConnectIP: "169.254.20.2"},
			view.VPCPeering{LocalConnectIP: "169.254.20.4/29"}},
		{"unchanged", "169.254.20.1/29", storedPeering{LocalConnectIP: "169.254.20.1/29", RemoteConnectIP: "169.254.20.2"},
			view.VPCPeering{LocalConnectIP: "169.254.20.1/29", RemoteConnectIP: "169.254.20.2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			self := testVPC(alphaEID, "alpha", peering(betaEID, tt.connectIP))
			// The type may be empty, when the annotation comes from GitOps
			tt.stored.RemoteVpc = betaEID
			if err := setStoredPeerings(self, []storedPeering{tt.stored}); err != nil {
				t.Fatal(err)
			}
			got := peeringViews(self, newPeerIndex([]*v1.Vpc{self, testVPC(betaEID, "beta")}))[0]
			if got.Range != tt.want.Range || got.LocalConnectIP != tt.want.LocalConnectIP || got.RemoteConnectIP != tt.want.RemoteConnectIP {
				t.Errorf("overrides = %+v, want %+v", got, tt.want)
			}
			if got.Type != string(PeeringTypeInternal) {
				t.Errorf("type = %s, want internal", got.Type)
			}
		})
	}
}

func TestPlanPeeringsRefusesTheIDOfASubnet(t *testing.T) {
	const subnetID = "spx-0000002a-0000-4000-8000-000000000000"
	self := testVPC(alphaEID, "alpha")
	_, err := planPeerings(self, []PeeringInput{{Type: PeeringTypeExternal, VPC: subnetID}}, newPeerIndex([]*v1.Vpc{self}), []string{subnetID})
	var validationErr ValidationError
	if !errors.As(err, &validationErr) || !strings.Contains(err.Error(), "is the ID of a subnet") {
		t.Errorf("planPeerings() error = %v, want a validation error", err)
	}
}

func TestPeeringViewsSingleFamily(t *testing.T) {
	tests := []struct {
		connectIP string
		want      view.PeeringLink
	}{
		{"169.254.10.1/30", view.PeeringLink{LocalIPv4: "169.254.10.1/30", NextHopIPv4: "169.254.10.2"}},
		{"fd00:169:254::a01/126", view.PeeringLink{LocalIPv6: "fd00:169:254::a01/126", NextHopIPv6: "fd00:169:254::a02"}},
		// The IPv6 address is not the image of the IPv4 one
		{"169.254.10.1/30,fd00:169:254::b01/126", view.PeeringLink{LocalIPv4: "169.254.10.1/30", NextHopIPv4: "169.254.10.2"}},
	}
	for _, tt := range tests {
		self := testVPC(alphaEID, "alpha", peering(betaEID, tt.connectIP))
		if got := peeringViews(self, newPeerIndex([]*v1.Vpc{self}))[0].Link; got != tt.want {
			t.Errorf("link of %s = %+v, want %+v", tt.connectIP, got, tt.want)
		}
	}
}

// TestWideLinkChecksBothSides changes one side of an established peering whose addresses are overridden
func TestWideLinkChecksBothSides(t *testing.T) {
	declare := func(vpc *v1.Vpc, remote, local, remoteIP string) *v1.Vpc {
		link, err := parseLinkAddresses(local, remoteIP)
		if err != nil {
			t.Fatal(err)
		}
		if err := addPeering(vpc, peering(remote, link.connectIP()), storedPeering{RemoteVpc: remote, Type: PeeringTypeInternal, LocalConnectIP: local, RemoteConnectIP: remoteIP}); err != nil {
			t.Fatal(err)
		}
		return vpc
	}
	tests := []struct {
		name, local, remote string
		wantErr             bool
	}{
		{"unchanged", "169.254.20.10/24", "169.254.20.20", false},
		{"remote address only", "169.254.20.10/24", "169.254.20.30", true},
		{"local address expected by the peer", "169.254.20.30/24", "169.254.20.20", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			self := declare(testVPC(alphaEID, "alpha"), betaEID, "169.254.20.10/24", "169.254.20.20")
			peer := declare(testVPC(betaEID, "beta"), alphaEID, "169.254.20.20/24", "169.254.20.10")
			input := PeeringInput{Type: PeeringTypeInternal, VPC: "beta", LocalConnectIP: tt.local, RemoteConnectIP: tt.remote}
			_, err := planPeerings(self, []PeeringInput{input}, newPeerIndex([]*v1.Vpc{self, peer}), nil)
			if (err != nil) != tt.wantErr {
				t.Fatalf("planPeerings() error = %v, want error %v", err, tt.wantErr)
			}
			if tt.wantErr && !strings.Contains(err.Error(), "set localConnectIP 169.254.20.10/24 and remoteConnectIP 169.254.20.20") {
				t.Errorf("planPeerings() error = %v, want the addresses expected by the peer", err)
			}
		})
	}

	// Both sides report the mismatch when only one expects the address of the other
	self := declare(testVPC(alphaEID, "alpha"), betaEID, "169.254.20.10/24", "169.254.20.20")
	peer := declare(testVPC(betaEID, "beta"), alphaEID, "169.254.20.30/24", "169.254.20.10")
	project := newPeerIndex([]*v1.Vpc{self, peer})
	for _, vpc := range []*v1.Vpc{self, peer} {
		if status := peeringViews(vpc, project)[0].Status; status != PeeringStatusMismatch {
			t.Errorf("status on %s = %s, want %s", vpc.Name, status, PeeringStatusMismatch)
		}
	}
}

func TestPeeringViewsPeerFamily(t *testing.T) {
	const local = "169.254.10.2/30,fd00:169:254::a02/126"
	tests := []struct {
		name, ours, theirs, status, hopIPv4, hopIPv6 string
	}{
		{"both families", local, "169.254.10.1/30,fd00:169:254::a01/126", PeeringStatusEstablished, "169.254.10.1", "fd00:169:254::a01"},
		{"peer with IPv4 only", local, "169.254.10.1/30", PeeringStatusEstablished, "169.254.10.1", ""},
		{"peer with IPv6 only", local, "fd00:169:254::a01/126", PeeringStatusEstablished, "", "fd00:169:254::a01"},
		{"no common family", "169.254.10.2/30", "fd00:169:254::a01/126", PeeringStatusMismatch, "169.254.10.1", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			self, peer := testVPC(alphaEID, "alpha", peering(betaEID, tt.ours)), testVPC(betaEID, "beta", peering(alphaEID, tt.theirs))
			got := peeringViews(self, newPeerIndex([]*v1.Vpc{self, peer}))[0]
			if got.Status != tt.status || got.Link.NextHopIPv4 != tt.hopIPv4 || got.Link.NextHopIPv6 != tt.hopIPv6 {
				t.Errorf("peering = %+v", got)
			}
		})
	}
}

func TestOverridesAreTrimmed(t *testing.T) {
	self := testVPC(alphaEID, "alpha")
	input := PeeringInput{Type: PeeringTypeInternal, VPC: " beta ", LocalConnectIP: " 169.254.20.10/24 ", RemoteConnectIP: " 169.254.20.20 "}
	planned, err := planPeerings(self, []PeeringInput{input}, newPeerIndex([]*v1.Vpc{self, testVPC(betaEID, "beta")}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if s := planned[0].stored(); s.LocalConnectIP != "169.254.20.10/24" || s.RemoteConnectIP != "169.254.20.20" {
		t.Errorf("stored peering = %+v", s)
	}
	// A value stored with spaces is still read
	link, ok := declaredLink(planned[0].kubeOvn(), storedPeering{RemoteConnectIP: " 169.254.20.20 "})
	if !ok || link != planned[0].link {
		t.Errorf("declaredLink() = %+v, want %+v", link, planned[0].link)
	}
}

func TestPeeringCandidates(t *testing.T) {
	self := testVPC(alphaEID, "alpha", peering(betaEID, "169.254.1.1/30"))
	gitops := testVPC(deltaEID, "delta")
	gitops.Labels[spxId.SpxLabelGitops] = "true"
	project := newPeerIndex([]*v1.Vpc{self, testVPC(betaEID, "beta", peering(alphaEID, "169.254.1.2/30")), testVPC(gammaEID, "gamma"), gitops})

	got := peeringCandidates(self, project)
	want := map[string]view.PeeringCandidate{
		betaEID:  {EId: betaEID, ID: "beta", Peered: true, DeclaresPeering: true},
		gammaEID: {EId: gammaEID, ID: "gamma", ReciprocalAllowed: true},
		deltaEID: {EId: deltaEID, ID: "delta", Gitops: "true"},
	}
	if len(got) != len(want) {
		t.Fatalf("peeringCandidates() = %+v", got)
	}
	for _, c := range got {
		if c != want[c.EId] {
			t.Errorf("candidate %s = %+v, want %+v", c.EId, c, want[c.EId])
		}
	}
}

func TestIsPeeringNextHop(t *testing.T) {
	vpc := testVPC(alphaEID, "alpha",
		peering(betaEID, "169.254.10.1/30,fd00:169:254::a01/126"),
		peering(gammaEID, "169.254.20.10/24,fd00:169:254::140a/120"), // address of the peer unknown
		peering(deltaEID, "169.254.30.10/24,fd00:169:254::1e0a/120"),
		peering("ipv4-only", "169.254.40.1/30"),
		peering("ipv6-only", "fd00:169:254::3201/126"),
	)
	if err := setStoredPeerings(vpc, []storedPeering{{RemoteVpc: deltaEID, LocalConnectIP: "169.254.30.10/24", RemoteConnectIP: "169.254.30.20"}}); err != nil {
		t.Fatal(err)
	}
	links := peeringLinks(vpc)
	tests := []struct {
		nextHop, cidr string
		want          bool
	}{
		{"169.254.10.2", "10.33.0.0/16", true},
		{"fd00:169:254::a02", "fd00:33::/64", true},
		{"169.254.20.200", "10.33.0.0/16", true},
		{"169.254.30.20", "10.33.0.0/16", true},
		{"fd00:169:254::1e14", "fd00:33::/64", true},
		{"169.254.30.21", "10.33.0.0/16", false}, // not the configured address of the peer
		{"fd00:169:254::1e15", "fd00:33::/64", false},
		{"169.254.40.2", "10.33.0.0/16", true},
		{"fd00:169:254::2802", "fd00:33::/64", false}, // the link has no IPv6
		{"fd00:169:254::3202", "fd00:33::/64", true},
		{"169.254.50.2", "10.33.0.0/16", false},      // the link has no IPv4
		{"169.254.10.1", "10.33.0.0/16", false},      // own address
		{"169.254.10.3", "10.33.0.0/16", false},      // broadcast
		{"169.254.11.2", "10.33.0.0/16", false},      // outside the links
		{"169.254.10.2", "fd00:33::/64", false},      // family mismatch
		{"fd00:169:254::a02", "10.33.0.0/16", false}, // family mismatch
		{"fd00:169:255::a02", "fd00:33::/64", false}, // outside the IPv6 image
		{"not-an-ip", "10.33.0.0/16", false},
	}
	for _, tt := range tests {
		if got := isPeeringNextHop(links, tt.nextHop, tt.cidr); got != tt.want {
			t.Errorf("isPeeringNextHop(%s, %s) = %v, want %v", tt.nextHop, tt.cidr, got, tt.want)
		}
	}
}

func TestParseStaticRoutesThroughPeering(t *testing.T) {
	subnets := []view.SubnetView{{ObjectMeta: view.ObjectMeta{Name: "rt1"}, Spec: view.SubnetSpec{CIDRBlock: "10.0.0.0/24"}}}
	links := peeringLinks(testVPC(alphaEID, "alpha", peering(betaEID, "169.254.10.1/30,fd00:169:254::a01/126")))
	route := []view.StaticRoute{{Policy: "policyDst", CIDR: "10.33.0.0/16", NextHopIP: "169.254.10.2", RouteTable: "rt1"}}

	if _, err := parseStaticRoutes(t.Context(), subnets, route, map[string]view.StaticRoute{}, links); err != nil {
		t.Errorf("route through the peering rejected: %v", err)
	}
	// Without the peering (removed), the route is rejected
	_, err := parseStaticRoutes(t.Context(), subnets, route, map[string]view.StaticRoute{}, nil)
	var validationErr ValidationError
	if err == nil || !errors.As(err, &validationErr) {
		t.Errorf("route through a removed peering accepted, error = %v", err)
	}
}
