package vpc

import (
	"errors"
	"testing"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/gc/resources/testhelper"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/informers"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/models/view"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/pkg/config"

	v1 "github.com/kubeovn/kube-ovn/pkg/apis/kubeovn/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/cache"
)

// setupUpdate seeds the fake Kube-OVN client and the VPC/Subnet informers with the given VPCs
func setupUpdate(t *testing.T, vpcs ...*v1.Vpc) {
	t.Helper()
	objects := make([]runtime.Object, 0, len(vpcs))
	vpcIndexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	for _, vpc := range vpcs {
		objects = append(objects, vpc.DeepCopy())
		raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(vpc)
		if err != nil {
			t.Fatal(err)
		}
		if err := vpcIndexer.Add(&unstructured.Unstructured{Object: raw}); err != nil {
			t.Fatal(err)
		}
	}
	subnet := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "rt1", "labels": map[string]any{"superphenix.net/projectID": testProject}},
		"spec":     map[string]any{"vpc": alphaEID, "cidrBlock": "10.0.0.0/24"},
	}}
	subnetIndexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	if err := subnetIndexer.Add(subnet); err != nil {
		t.Fatal(err)
	}

	oldClient := config.KubeOvnClient
	oldVPC, hadVPC := informers.WatcherSet[informers.VPC]
	oldSubnet, hadSubnet := informers.WatcherSet[informers.Subnet]
	t.Cleanup(func() {
		config.KubeOvnClient = oldClient
		restore := func(key string, w informers.Watcher, had bool) {
			if had {
				informers.WatcherSet[key] = w
			} else {
				delete(informers.WatcherSet, key)
			}
		}
		restore(informers.VPC, oldVPC, hadVPC)
		restore(informers.Subnet, oldSubnet, hadSubnet)
	})

	config.KubeOvnClient = testhelper.NewFakeKubeOvnClientset(objects...)
	informers.WatcherSet[informers.VPC] = informers.Watcher{Indexer: vpcIndexer}
	informers.WatcherSet[informers.Subnet] = informers.Watcher{Indexer: subnetIndexer}
}

func getVPC(t *testing.T, name string) *v1.Vpc {
	t.Helper()
	vpc, err := config.KubeOvnClient.KubeovnV1().Vpcs().Get(t.Context(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return vpc
}

func TestUpdateVPCReciprocal(t *testing.T) {
	route := &v1.StaticRoute{Policy: v1.PolicyDst, CIDR: "1.2.3.4/32", NextHopIP: "10.0.0.10", RouteTable: "rt1"}
	self := testVPC(alphaEID, "alpha")
	self.Spec.StaticRoutes = []*v1.StaticRoute{route}
	setupUpdate(t, self, testVPC(betaEID, "beta", peering(gammaEID, "169.254.1.1/30")), testVPC(gammaEID, "gamma"))

	info := UpdateVPCInfo{Peerings: &[]PeeringInput{{Type: PeeringTypeInternal, VPC: "beta", Range: "169.254.10.0/30", Reciprocal: true}}}
	if err := info.UpdateVPC(t.Context(), testProject, alphaEID); err != nil {
		t.Fatalf("UpdateVPC() error = %v", err)
	}

	alpha, beta := getVPC(t, alphaEID), getVPC(t, betaEID)
	if len(alpha.Spec.VpcPeerings) != 1 || alpha.Spec.VpcPeerings[0].LocalConnectIP != "169.254.10.2/30,fd00:169:254::a02/126" {
		t.Errorf("alpha peerings = %+v", alpha.Spec.VpcPeerings)
	}
	if len(alpha.Spec.StaticRoutes) != 1 || alpha.Spec.StaticRoutes[0].NextHopIP != route.NextHopIP {
		t.Errorf("alpha static routes were not kept: %+v", alpha.Spec.StaticRoutes)
	}
	if len(beta.Spec.VpcPeerings) != 2 || beta.Spec.VpcPeerings[1].LocalConnectIP != "169.254.10.1/30,fd00:169:254::a01/126" {
		t.Errorf("beta peerings = %+v", beta.Spec.VpcPeerings)
	}
	if s := storedPeerings(beta)[alphaEID]; s.Type != PeeringTypeInternal || s.Range != "169.254.10.0/30" {
		t.Errorf("beta stored peering = %+v", s)
	}
}

func TestUpdateVPCKeepsPeeringsAndBlocksRemovalWithRoutes(t *testing.T) {
	self := testVPC(alphaEID, "alpha", peering(betaEID, "169.254.10.2/30,fd00:169:254::a02/126"))
	setupUpdate(t, self, testVPC(betaEID, "beta"))

	// Static routes only: the peerings are kept and can be used as next hop
	routes := []view.StaticRoute{{Policy: "policyDst", CIDR: "10.33.0.0/16", NextHopIP: "169.254.10.1", RouteTable: "rt1"}}
	if err := (&UpdateVPCInfo{StaticRoutes: &routes}).UpdateVPC(t.Context(), testProject, alphaEID); err != nil {
		t.Fatalf("UpdateVPC() error = %v", err)
	}
	if alpha := getVPC(t, alphaEID); len(alpha.Spec.VpcPeerings) != 1 || len(alpha.Spec.StaticRoutes) != 1 {
		t.Fatalf("alpha = %+v", alpha.Spec)
	}

	// Removing the peering while the route goes through it is refused
	err := (&UpdateVPCInfo{Peerings: &[]PeeringInput{}}).UpdateVPC(t.Context(), testProject, alphaEID)
	var validationErr ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("UpdateVPC() error = %v, want a validation error", err)
	}
	if alpha := getVPC(t, alphaEID); len(alpha.Spec.VpcPeerings) != 1 {
		t.Errorf("peering removed despite the error: %+v", alpha.Spec.VpcPeerings)
	}

	// Removing both is accepted
	empty := []view.StaticRoute{}
	if err := (&UpdateVPCInfo{StaticRoutes: &empty, Peerings: &[]PeeringInput{}}).UpdateVPC(t.Context(), testProject, alphaEID); err != nil {
		t.Fatalf("UpdateVPC() error = %v", err)
	}
	if alpha := getVPC(t, alphaEID); len(alpha.Spec.VpcPeerings) != 0 || alpha.Annotations[PeeringsAnnotation] != "" {
		t.Errorf("alpha = %+v %v", alpha.Spec.VpcPeerings, alpha.Annotations)
	}
}

func TestUpdateVPCRejectsGitOps(t *testing.T) {
	self := testVPC(alphaEID, "alpha")
	self.Labels["superphenix.net/gitops"] = "true"
	setupUpdate(t, self)
	if err := (&UpdateVPCInfo{Peerings: &[]PeeringInput{}}).UpdateVPC(t.Context(), testProject, alphaEID); err == nil {
		t.Error("UpdateVPC() accepted a GitOps VPC")
	}
}
