package sfsiaas_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/util/yaml"
)

const (
	projectA = "11111111-1111-1111-1111-111111111111"
	projectB = "33333333-3333-3333-3333-333333333333"
)

type renderedVpc struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		VpcPeerings []struct {
			RemoteVpc      string `json:"remoteVpc"`
			LocalConnectIP string `json:"localConnectIP"`
		} `json:"vpcPeerings"`
		StaticRoutes []struct {
			CIDR      string `json:"cidr"`
			NextHopIP string `json:"nextHopIP"`
			Policy    string `json:"policy"`
		} `json:"staticRoutes"`
	} `json:"spec"`
}

func effectiveID(projectID, localID string) string {
	return "spx-" + uuid.NewSHA1(uuid.MustParse(projectID), []byte(localID)).String()
}

// peeringIPs reimplements sfs-iaas.vpcPeerings: it returns the IPv4 localConnectIP of self and the
// IPv4 address of the peer (ipv6Link gives the IPv6 ones). The Superphenix API must compute the
// same range for peerings it creates.
func peeringIPs(self, peer string) (string, string) {
	pair := []string{self, peer}
	sort.Strings(pair)
	sum := sha256.Sum256([]byte(pair[0] + "/" + pair[1]))
	value, _ := strconv.ParseUint(hex.EncodeToString(sum[:])[:5], 16, 32)
	block := value % (253 * 64)
	third := 1 + block/64
	if third >= 169 {
		third++
	}
	base := (block % 64) * 4
	local, remote := base+1, base+2
	if pair[0] != self {
		local, remote = remote, local
	}
	return fmt.Sprintf("169.254.%d.%d/30", third, local), fmt.Sprintf("169.254.%d.%d", third, remote)
}

// ipv6Link maps an address of the IPv4 link (169.254.X.Y[/P]) to the IPv6 link: fd00:169:254::XXYY[/96+P].
func ipv6Link(ipv4 string) string {
	address, prefix, hasPrefix := strings.Cut(ipv4, "/")
	octets := strings.Split(address, ".")
	third, _ := strconv.Atoi(octets[2])
	fourth, _ := strconv.Atoi(octets[3])
	ipv6 := fmt.Sprintf("fd00:169:254::%x", third*256+fourth)
	if hasPrefix {
		bits, _ := strconv.Atoi(prefix)
		ipv6 += fmt.Sprintf("/%d", 96+bits)
	}
	return ipv6
}

func ipv4Part(localConnectIP string) string {
	return strings.Split(localConnectIP, ",")[0]
}

// subnet returns the values of a subnet of the VPC with the protocol.
func subnet(vpc, protocol string) string {
	return fmt.Sprintf("subnets:\n  s-%s:\n    location: az\n    vpc: %s\n    protocol: %s\n    cidrBlock: 10.0.0.0/24\n", vpc, vpc, protocol)
}

func renderVpcs(t *testing.T, projectID, values string) ([]renderedVpc, error) {
	t.Helper()
	cmd := exec.Command("helm", "template", "test", ".", "--show-only", "templates/network/vpcs.yaml", "-f", "-",
		"--set", "location=az,organizationID=22222222-2222-2222-2222-222222222222,projectID="+projectID)
	cmd.Stdin = bytes.NewBufferString(values)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, stderr.String())
	}
	var vpcs []renderedVpc
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(output), 4096)
	for {
		var vpc renderedVpc
		if err := decoder.Decode(&vpc); err == io.EOF {
			return vpcs, nil
		} else if err != nil {
			t.Fatalf("decode rendered resource: %v", err)
		}
		if vpc.Kind == "Vpc" {
			vpcs = append(vpcs, vpc)
		}
	}
}

func TestVpcPeeringAcrossProjects(t *testing.T) {
	vpcA, vpcB := effectiveID(projectA, "a"), effectiveID(projectB, "b")
	renderedA, err := renderVpcs(t, projectA, fmt.Sprintf("vpcs:\n  a:\n    location: az\n    peerings:\n    - vpc: %s\n      routes: [10.33.0.0/16]\n", vpcB))
	if err != nil {
		t.Fatal(err)
	}
	renderedB, err := renderVpcs(t, projectB, fmt.Sprintf("vpcs:\n  b:\n    location: az\n    peerings:\n    - vpc: %s\n", vpcA))
	if err != nil {
		t.Fatal(err)
	}
	if len(renderedA) != 1 || len(renderedB) != 1 {
		t.Fatalf("expected one VPC per project, got %d and %d", len(renderedA), len(renderedB))
	}
	a, b := renderedA[0], renderedB[0]

	localA, nextHopA := peeringIPs(vpcA, vpcB)
	localB, _ := peeringIPs(vpcB, vpcA)
	if len(a.Spec.VpcPeerings) != 1 || a.Spec.VpcPeerings[0].RemoteVpc != vpcB || ipv4Part(a.Spec.VpcPeerings[0].LocalConnectIP) != localA {
		t.Errorf("VPC a peerings = %+v, want remote %s with %s", a.Spec.VpcPeerings, vpcB, localA)
	}
	if len(b.Spec.VpcPeerings) != 1 || b.Spec.VpcPeerings[0].RemoteVpc != vpcA || ipv4Part(b.Spec.VpcPeerings[0].LocalConnectIP) != localB {
		t.Errorf("VPC b peerings = %+v, want remote %s with %s", b.Spec.VpcPeerings, vpcA, localB)
	}
	if localA == localB || strings.TrimSuffix(localB, "/30") != nextHopA {
		t.Errorf("connection IPs %s and %s are not the two ends of the same /30", localA, localB)
	}
	if len(a.Spec.StaticRoutes) != 1 || a.Spec.StaticRoutes[0].CIDR != "10.33.0.0/16" || a.Spec.StaticRoutes[0].NextHopIP != nextHopA || a.Spec.StaticRoutes[0].Policy != "policyDst" {
		t.Errorf("VPC a static routes = %+v, want 10.33.0.0/16 via %s", a.Spec.StaticRoutes, nextHopA)
	}
	if len(b.Spec.StaticRoutes) != 0 {
		t.Errorf("VPC b has static routes %+v, want none", b.Spec.StaticRoutes)
	}
}

func TestVpcPeeringWithinProject(t *testing.T) {
	vpcs, err := renderVpcs(t, projectA, `vpcs:
  a:
    location: az
    staticRoutes: [{cidr: 1.2.3.0/24, nextHopIP: 10.0.0.1}]
    peerings: [{vpc: b, routes: [10.33.0.0/16]}]
  b:
    location: az
    peerings: [{vpc: a, routes: [10.32.0.0/16]}]
`)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{effectiveID(projectA, "a"): effectiveID(projectA, "b"), effectiveID(projectA, "b"): effectiveID(projectA, "a")}
	for _, vpc := range vpcs {
		peer := ids[vpc.Metadata.Name]
		local, nextHop := peeringIPs(vpc.Metadata.Name, peer)
		if len(vpc.Spec.VpcPeerings) != 1 || vpc.Spec.VpcPeerings[0].RemoteVpc != peer || ipv4Part(vpc.Spec.VpcPeerings[0].LocalConnectIP) != local {
			t.Errorf("VPC %s peerings = %+v, want remote %s with %s", vpc.Metadata.Name, vpc.Spec.VpcPeerings, peer, local)
		}
		last := vpc.Spec.StaticRoutes[len(vpc.Spec.StaticRoutes)-1]
		if last.NextHopIP != nextHop {
			t.Errorf("VPC %s peering route = %+v, want next hop %s", vpc.Metadata.Name, last, nextHop)
		}
	}
}

func TestVpcPeeringRange(t *testing.T) {
	for i := range 5000 {
		self, peer := uuid.NewString(), uuid.NewString()
		local, remote := peeringIPs("spx-"+self, "spx-"+peer)
		octets := strings.Split(strings.TrimSuffix(local, "/30"), ".")
		third, _ := strconv.Atoi(octets[2])
		if octets[0] != "169" || octets[1] != "254" || third == 0 || third == 169 || third == 255 {
			t.Fatalf("iteration %d: %s is outside the allowed ranges", i, local)
		}
		if back, _ := peeringIPs("spx-"+peer, "spx-"+self); strings.TrimSuffix(back, "/30") != remote {
			t.Fatalf("iteration %d: peer computes %s, want %s", i, back, remote)
		}
	}
}

func TestVpcPeeringErrors(t *testing.T) {
	var tooMany strings.Builder
	for range 17 {
		fmt.Fprintf(&tooMany, "    - vpc: spx-%s\n", uuid.NewString())
	}
	remote := "spx-" + uuid.NewString()
	tests := []struct {
		name   string
		values string
		want   string
	}{
		{"too many peers", "vpcs:\n  a:\n    location: az\n    peerings:\n" + tooMany.String(), "at most 16"},
		{"unknown reference", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: nope}]", "neither a VPC of the project nor an effectiveID"},
		{"missing reference", "vpcs:\n  a:\n    location: az\n    peerings: [{routes: []}]", "peerings[0].vpc is required"},
		{"self by local ID", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: a}]", "cannot peer with itself"},
		{"self by effective ID", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: " + effectiveID(projectA, "a") + "}]", "cannot peer with itself"},
		{"duplicate", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: " + remote + "}, {vpc: " + remote + "}]", "already peered"},
		{"not reciprocal", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: b}]\n  b:\n    location: az", "VPC b must also declare a peering to a"},
		{"other location", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: b}]\n  b:\n    location: other\n    peerings: [{vpc: a}]", "same location"},
		{"invalid route", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: " + remote + ", routes: [10.0.0.0]}]", "not an IPv4 or IPv6 CIDR"},
		{"IPv6 route on an IPv4 VPC", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: " + remote + ", routes: ['fd00::/64']}]\n" + subnet("a", "IPv4"), "is IPv6 but the subnets of the VPC are IPv4 only"},
		{"IPv4 route on an IPv6 VPC", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: " + remote + ", routes: [10.0.0.0/8]}]\n" + subnet("a", "IPv6"), "is IPv4 but the subnets of the VPC are IPv6 only"},
		{"IPv4 route to an IPv6 peer", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: b, routes: [10.0.0.0/8]}]\n  b:\n    location: az\n    peerings: [{vpc: a}]\n" + subnet("b", "IPv6"), "subnets of VPC b are IPv6 only"},
		{"invalid protocol", "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: " + remote + "}]\n" + subnet("a", "IPv5"), "must be IPv4, IPv6 or Dual"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := renderVpcs(t, projectA, tt.values)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestVpcPeeringCollision(t *testing.T) {
	self := effectiveID(projectA, "a")
	seen := map[string]string{}
	var first, second string
	for i := 0; first == ""; i++ {
		peer := effectiveID(projectB, strconv.Itoa(i))
		local, _ := peeringIPs(self, peer)
		octets := strings.Split(strings.TrimSuffix(local, "/30"), ".")
		last, _ := strconv.Atoi(octets[3])
		network := fmt.Sprintf("%s.%d", octets[2], last/4)
		if other, ok := seen[network]; ok {
			first, second = other, peer
		}
		seen[network] = peer
	}
	_, err := renderVpcs(t, projectA, fmt.Sprintf("vpcs:\n  a:\n    location: az\n    peerings: [{vpc: %s}, {vpc: %s}]", first, second))
	if err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Errorf("error = %v, want a collision", err)
	}
}

func TestVpcPeeringOverrides(t *testing.T) {
	vpcA, vpcB := effectiveID(projectA, "a"), effectiveID(projectB, "b")
	tests := []struct {
		name           string
		peeringA       string
		peeringB       string
		localA, localB string
	}{
		{"range", "range: 169.254.10.4/30", "range: 169.254.10.4/30", "", ""},
		{"addresses", "localConnectIP: 169.254.20.1/29, remoteConnectIP: 169.254.20.6", "localConnectIP: 169.254.20.6/29, remoteConnectIP: 169.254.20.1", "169.254.20.1/29", "169.254.20.6/29"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			peering := func(remote, override string) string {
				return fmt.Sprintf("[{vpc: %s, routes: [10.0.0.0/8], %s}]", remote, override)
			}
			renderedA, err := renderVpcs(t, projectA, "vpcs:\n  a:\n    location: az\n    peerings: "+peering(vpcB, tt.peeringA)+"\n")
			if err != nil {
				t.Fatal(err)
			}
			renderedB, err := renderVpcs(t, projectB, "vpcs:\n  b:\n    location: az\n    peerings: "+peering(vpcA, tt.peeringB)+"\n")
			if err != nil {
				t.Fatal(err)
			}
			a, b := renderedA[0], renderedB[0]
			localA, localB := ipv4Part(a.Spec.VpcPeerings[0].LocalConnectIP), ipv4Part(b.Spec.VpcPeerings[0].LocalConnectIP)
			if tt.localA == "" {
				// The range keeps the effectiveID order to assign .1 and .2
				tt.localA, tt.localB = "169.254.10.6/30", "169.254.10.5/30"
				if vpcA < vpcB {
					tt.localA, tt.localB = tt.localB, tt.localA
				}
			}
			if localA != tt.localA || localB != tt.localB {
				t.Errorf("connection IPs = %s and %s, want %s and %s", localA, localB, tt.localA, tt.localB)
			}
			if hop := a.Spec.StaticRoutes[0].NextHopIP; hop != strings.Split(localB, "/")[0] {
				t.Errorf("VPC a routes to %s, want %s", hop, localB)
			}
			if hop := b.Spec.StaticRoutes[0].NextHopIP; hop != strings.Split(localA, "/")[0] {
				t.Errorf("VPC b routes to %s, want %s", hop, localA)
			}
		})
	}
}

func TestVpcPeeringOverrideErrors(t *testing.T) {
	remote, other := "spx-"+uuid.NewString(), "spx-"+uuid.NewString()
	hashed, _ := peeringIPs(effectiveID(projectA, "a"), remote)
	hashedNetwork := strings.Join(strings.Split(hashed, ".")[:3], ".") + ".0/24"
	tests := []struct {
		name    string
		peering string
		want    string
	}{
		{"range and addresses", "{vpc: " + remote + ", range: 169.254.1.0/30, localConnectIP: 169.254.1.1/30, remoteConnectIP: 169.254.1.2}", "mutually exclusive"},
		{"local address alone", "{vpc: " + remote + ", localConnectIP: 169.254.1.1/30}", "remoteConnectIP is required"},
		{"remote address alone", "{vpc: " + remote + ", remoteConnectIP: 169.254.1.2}", "localConnectIP is required"},
		{"range outside link-local", "{vpc: " + remote + ", range: 10.0.0.0/30}", "must be a /30 of 169.254.0.0/16"},
		{"range not a /30", "{vpc: " + remote + ", range: 169.254.1.0/29}", "must be a /30 of 169.254.0.0/16"},
		{"range not aligned", "{vpc: " + remote + ", range: 169.254.1.1/30}", "not the network address"},
		{"address outside link-local", "{vpc: " + remote + ", localConnectIP: 10.0.0.1/30, remoteConnectIP: 10.0.0.2}", "must be an address of 169.254.0.0/16 with a prefix"},
		{"address prefix too long", "{vpc: " + remote + ", localConnectIP: 169.254.1.1/31, remoteConnectIP: 169.254.1.0}", "must be an address of 169.254.0.0/16 with a prefix"},
		{"remote with prefix", "{vpc: " + remote + ", localConnectIP: 169.254.1.1/30, remoteConnectIP: 169.254.1.2/30}", "without prefix"},
		{"different networks", "{vpc: " + remote + ", localConnectIP: 169.254.1.1/30, remoteConnectIP: 169.254.1.5}", "same network"},
		{"same address", "{vpc: " + remote + ", localConnectIP: 169.254.1.1/30, remoteConnectIP: 169.254.1.1}", "same network"},
		{"broadcast", "{vpc: " + remote + ", localConnectIP: 169.254.1.1/30, remoteConnectIP: 169.254.1.3}", "network or broadcast"},
		{"overlapping overrides", "{vpc: " + remote + ", range: 169.254.1.4/30}, {vpc: " + other + ", localConnectIP: 169.254.1.1/29, remoteConnectIP: 169.254.1.2}", "overlap"},
		{"override overlaps a hashed range", "{vpc: " + remote + "}, {vpc: " + other + ", localConnectIP: " + strings.Replace(hashedNetwork, ".0/24", ".1/24", 1) + ", remoteConnectIP: " + strings.Replace(hashedNetwork, ".0/24", ".254", 1) + "}", "overlap"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := renderVpcs(t, projectA, "vpcs:\n  a:\n    location: az\n    peerings: ["+tt.peering+"]")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestVpcPeeringFamilies(t *testing.T) {
	vpcA, remote := effectiveID(projectA, "a"), "spx-"+uuid.NewString()
	local, nextHop := peeringIPs(vpcA, remote)
	tests := []struct {
		name     string
		subnets  string
		routes   string
		connect  string
		nextHops []string
	}{
		{"no subnet", "", "[10.0.0.0/8, 'fd00:10::/64']", local + "," + ipv6Link(local), []string{nextHop, ipv6Link(nextHop)}},
		{"IPv4", subnet("a", "IPv4"), "[10.0.0.0/8]", local, []string{nextHop}},
		{"IPv6", subnet("a", "IPv6"), "['fd00:10::/64']", ipv6Link(local), []string{ipv6Link(nextHop)}},
		{"Dual", subnet("a", "Dual"), "[10.0.0.0/8, 'fd00:10::/64']", local + "," + ipv6Link(local), []string{nextHop, ipv6Link(nextHop)}},
		{"default protocol", strings.Replace(subnet("a", "Dual"), "    protocol: Dual\n", "", 1), "['fd00:10::/64']", local + "," + ipv6Link(local), []string{ipv6Link(nextHop)}},
		{"IPv4 and IPv6 subnets", subnet("a", "IPv4") + "  s-b:\n    location: az\n    vpc: a\n    protocol: IPv6\n    cidrBlock: 'fd00::/64'\n", "[]", local + "," + ipv6Link(local), nil},
		{"subnet of another location", subnet("a", "IPv4") + "  s-b:\n    location: other\n    vpc: a\n    protocol: IPv6\n    cidrBlock: 'fd00::/64'\n", "[]", local, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vpcs, err := renderVpcs(t, projectA, fmt.Sprintf("vpcs:\n  a:\n    location: az\n    peerings: [{vpc: %s, routes: %s}]\n%s", remote, tt.routes, tt.subnets))
			if err != nil {
				t.Fatal(err)
			}
			if got := vpcs[0].Spec.VpcPeerings[0].LocalConnectIP; got != tt.connect {
				t.Errorf("localConnectIP = %s, want %s", got, tt.connect)
			}
			var hops []string
			for _, route := range vpcs[0].Spec.StaticRoutes {
				hops = append(hops, route.NextHopIP)
			}
			if strings.Join(hops, " ") != strings.Join(tt.nextHops, " ") {
				t.Errorf("next hops = %v, want %v", hops, tt.nextHops)
			}
		})
	}
}

func TestVpcPeeringIPv6Overrides(t *testing.T) {
	vpcs, err := renderVpcs(t, projectA, "vpcs:\n  a:\n    location: az\n    peerings: [{vpc: spx-"+uuid.NewString()+", routes: ['fd00:10::/64'], localConnectIP: 169.254.20.1/29, remoteConnectIP: 169.254.20.6}]\n"+subnet("a", "IPv6"))
	if err != nil {
		t.Fatal(err)
	}
	if got := vpcs[0].Spec.VpcPeerings[0].LocalConnectIP; got != "fd00:169:254::1401/125" {
		t.Errorf("localConnectIP = %s, want fd00:169:254::1401/125", got)
	}
	if got := vpcs[0].Spec.StaticRoutes[0].NextHopIP; got != "fd00:169:254::1406" {
		t.Errorf("next hop = %s, want fd00:169:254::1406", got)
	}
}
