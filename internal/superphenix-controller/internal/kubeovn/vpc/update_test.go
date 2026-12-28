package vpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/gc/resources/testhelper"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/informers"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/models/view"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/pkg/config"

	v1 "github.com/kubeovn/kube-ovn/pkg/apis/kubeovn/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktesting "k8s.io/client-go/testing"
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

// updateDirectly changes a VPC in the cluster but not in the informer
func updateDirectly(t *testing.T, name string, change func(vpc *v1.Vpc)) {
	t.Helper()
	vpc := getVPC(t, name)
	change(vpc)
	if _, err := config.KubeOvnClient.KubeovnV1().Vpcs().Update(t.Context(), vpc, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

// changeVPC changes a VPC in the cluster on behalf of another request
type changeVPC func(name string, change func(vpc *v1.Vpc))

// failUpdate makes the updates of a VPC fail, after running before. The fake client is locked meanwhile, before
// must only use the function it receives.
func failUpdate(t *testing.T, name string, before func(change changeVPC)) {
	t.Helper()
	client, ok := config.KubeOvnClient.(*testhelper.FakeKubeOvnClientset)
	if !ok {
		t.Fatal("not a fake client")
	}
	objects := client.ReactionChain[0]
	client.PrependReactor("update", "vpcs", func(action ktesting.Action) (bool, runtime.Object, error) {
		update, ok := action.(ktesting.UpdateAction)
		if !ok {
			return false, nil, nil
		}
		if vpc, ok := update.GetObject().(*v1.Vpc); !ok || vpc.Name != name {
			return false, nil, nil
		}
		before(func(name string, change func(vpc *v1.Vpc)) {
			_, obj, err := objects.React(ktesting.NewRootGetAction(action.GetResource(), name))
			vpc, ok := obj.(*v1.Vpc)
			if err != nil || !ok {
				t.Errorf("failed to get VPC %s: %v", name, err)
				return
			}
			change(vpc)
			if _, _, err := objects.React(ktesting.NewRootUpdateAction(action.GetResource(), vpc)); err != nil {
				t.Errorf("failed to change VPC %s: %v", name, err)
			}
		})
		return true, nil, errors.New("update failed")
	})
}

func TestUpdateVPCReciprocalChecksFreshPeer(t *testing.T) {
	tests := []struct {
		name   string
		change func(vpc *v1.Vpc)
	}{
		{"mismatching declaration", func(vpc *v1.Vpc) {
			vpc.Spec.VpcPeerings = []*v1.VpcPeering{peering(alphaEID, "169.254.50.1/30")}
		}},
		{"overlapping peering", func(vpc *v1.Vpc) {
			vpc.Spec.VpcPeerings = []*v1.VpcPeering{peering(gammaEID, "169.254.10.1/30")}
		}},
		{"managed by GitOps", func(vpc *v1.Vpc) { vpc.Labels["superphenix.net/gitops"] = "true" }},
		{"other project", func(vpc *v1.Vpc) { vpc.Labels["superphenix.net/projectID"] = "other" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupUpdate(t, testVPC(alphaEID, "alpha"), testVPC(betaEID, "beta"))
			updateDirectly(t, betaEID, tt.change)
			want := len(getVPC(t, betaEID).Spec.VpcPeerings)

			info := UpdateVPCInfo{Peerings: &[]PeeringInput{{Type: PeeringTypeInternal, VPC: "beta", Range: "169.254.10.0/30", Reciprocal: true}}}
			err := info.UpdateVPC(t.Context(), testProject, alphaEID)
			var validationErr ValidationError
			if !errors.As(err, &validationErr) {
				t.Errorf("UpdateVPC() error = %v, want a validation error", err)
			}
			if got := len(getVPC(t, betaEID).Spec.VpcPeerings); got != want {
				t.Errorf("beta has %d peerings, want %d", got, want)
			}
			if alpha := getVPC(t, alphaEID); len(alpha.Spec.VpcPeerings) != 0 || alpha.Annotations[PeeringsAnnotation] != "" {
				t.Errorf("alpha was not rolled back: %+v %v", alpha.Spec.VpcPeerings, alpha.Annotations)
			}
		})
	}
}

func TestUpdateVPCRollback(t *testing.T) {
	route := &v1.StaticRoute{Policy: v1.PolicyDst, CIDR: "1.2.3.4/32", NextHopIP: "10.0.0.10", RouteTable: "rt1"}
	tests := []struct {
		name string
		// before runs once the peering is declared on beta, before the failure of gamma
		before                       func(change changeVPC)
		wantAlpha, wantBeta, wantSRs int
	}{
		{"everything is undone", func(changeVPC) {}, 0, 1, 0},
		{"later update of the VPC is kept", func(change changeVPC) {
			change(alphaEID, func(vpc *v1.Vpc) { vpc.Spec.StaticRoutes = append(vpc.Spec.StaticRoutes, route) })
		}, 2, 2, 1},
		{"later removal of the peerings is kept", func(change changeVPC) {
			change(alphaEID, func(vpc *v1.Vpc) {
				vpc.Spec.VpcPeerings, vpc.Spec.StaticRoutes = nil, []*v1.StaticRoute{route}
			})
		}, 0, 1, 1},
		{"later change of the reciprocal is kept", func(change changeVPC) {
			change(betaEID, func(vpc *v1.Vpc) { vpc.Spec.VpcPeerings[1].LocalConnectIP = "169.254.60.1/30" })
		}, 0, 2, 0},
		{"reciprocal used by a later route is kept", func(change changeVPC) {
			change(betaEID, func(vpc *v1.Vpc) {
				vpc.Spec.StaticRoutes = []*v1.StaticRoute{{CIDR: "10.33.0.0/16", NextHopIP: "169.254.10.2"}}
			})
		}, 0, 2, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupUpdate(t, testVPC(alphaEID, "alpha"), testVPC(betaEID, "beta", peering(deltaEID, "169.254.1.1/30")), testVPC(gammaEID, "gamma"))
			failUpdate(t, gammaEID, tt.before)

			err := (&UpdateVPCInfo{Peerings: &[]PeeringInput{
				{Type: PeeringTypeInternal, VPC: "beta", Range: "169.254.10.0/30", Reciprocal: true},
				{Type: PeeringTypeInternal, VPC: "gamma", Reciprocal: true},
			}}).UpdateVPC(t.Context(), testProject, alphaEID)
			if err == nil {
				t.Fatal("UpdateVPC() succeeded")
			}
			alpha, beta := getVPC(t, alphaEID), getVPC(t, betaEID)
			if len(alpha.Spec.VpcPeerings) != tt.wantAlpha || len(alpha.Spec.StaticRoutes) != tt.wantSRs {
				t.Errorf("alpha has %d peerings and %d routes, want %d and %d", len(alpha.Spec.VpcPeerings), len(alpha.Spec.StaticRoutes), tt.wantAlpha, tt.wantSRs)
			}
			if len(beta.Spec.VpcPeerings) != tt.wantBeta || beta.Spec.VpcPeerings[0].RemoteVpc != deltaEID {
				t.Errorf("beta peerings = %+v, want %d", beta.Spec.VpcPeerings, tt.wantBeta)
			}
		})
	}
}

func TestSameNetworkConfigIgnoresDefaultPolicy(t *testing.T) {
	written, current := testVPC(alphaEID, "alpha"), testVPC(alphaEID, "alpha")
	written.Spec.StaticRoutes = []*v1.StaticRoute{{CIDR: "1.2.3.4/32", NextHopIP: "10.0.0.10"}}
	current.Spec.StaticRoutes = []*v1.StaticRoute{{Policy: v1.PolicyDst, CIDR: "1.2.3.4/32", NextHopIP: "10.0.0.10"}}
	if !sameNetworkConfig(current, written) {
		t.Error("the policy set by Kube-OVN is seen as a change")
	}
	current.Spec.StaticRoutes[0].NextHopIP = "10.0.0.11"
	if sameNetworkConfig(current, written) {
		t.Error("a changed next hop is not seen")
	}
}

func fakeClient(t *testing.T) *testhelper.FakeKubeOvnClientset {
	t.Helper()
	client, ok := config.KubeOvnClient.(*testhelper.FakeKubeOvnClientset)
	if !ok {
		t.Fatal("not a fake client")
	}
	return client
}

func TestUpdateVPCRollbackReadErrors(t *testing.T) {
	tests := []struct {
		name     string
		failures int
		declared bool // on both sides after the rollback
	}{
		{"transient error is retried", 1, false},
		{"both sides are kept when the VPC cannot be read", 100, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupUpdate(t, testVPC(alphaEID, "alpha"), testVPC(betaEID, "beta"), testVPC(gammaEID, "gamma"))
			failures := 0
			failUpdate(t, gammaEID, func(changeVPC) { failures = tt.failures })
			fakeClient(t).PrependReactor("get", "vpcs", func(action ktesting.Action) (bool, runtime.Object, error) {
				get, ok := action.(ktesting.GetAction)
				if !ok || get.GetName() != alphaEID || failures == 0 {
					return false, nil, nil
				}
				failures--
				return true, nil, errors.New("read failed")
			})

			err := (&UpdateVPCInfo{Peerings: &[]PeeringInput{
				{Type: PeeringTypeInternal, VPC: "beta", Reciprocal: true},
				{Type: PeeringTypeInternal, VPC: "gamma", Reciprocal: true},
			}}).UpdateVPC(t.Context(), testProject, alphaEID)
			if err == nil {
				t.Fatal("UpdateVPC() succeeded")
			}
			failures = 0
			onAlpha, onBeta := findPeering(getVPC(t, alphaEID), betaEID) != nil, findPeering(getVPC(t, betaEID), alphaEID) != nil
			if onAlpha != tt.declared || onBeta != tt.declared {
				t.Errorf("declared on alpha = %v and on beta = %v, want %v on both", onAlpha, onBeta, tt.declared)
			}
		})
	}
}

func TestUpdateVPCLostResponse(t *testing.T) {
	setupUpdate(t, testVPC(alphaEID, "alpha"), testVPC(betaEID, "beta"))
	client := fakeClient(t)
	objects, lost := client.ReactionChain[0], false
	client.PrependReactor("update", "vpcs", func(action ktesting.Action) (bool, runtime.Object, error) {
		if lost {
			return false, nil, nil
		}
		lost = true
		if _, _, err := objects.React(action); err != nil {
			t.Errorf("failed to save the VPC: %v", err)
		}
		return true, nil, context.DeadlineExceeded
	})

	info := UpdateVPCInfo{Peerings: &[]PeeringInput{{Type: PeeringTypeInternal, VPC: "beta", Reciprocal: true}}}
	if err := info.UpdateVPC(t.Context(), testProject, alphaEID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("UpdateVPC() error = %v", err)
	}
	if alpha := getVPC(t, alphaEID); len(alpha.Spec.VpcPeerings) != 0 || alpha.Annotations[PeeringsAnnotation] != "" {
		t.Errorf("alpha was not rolled back: %+v", alpha.Spec.VpcPeerings)
	}
}

func TestMaybeSaved(t *testing.T) {
	vpcs := schema.GroupResource{Resource: "vpcs"}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"no answer", context.Canceled, true},
		{"server timeout", apierrors.NewTimeoutError("timeout", 1), true},
		{"internal error", apierrors.NewInternalError(errors.New("internal")), true},
		{"conflict", apierrors.NewConflict(vpcs, alphaEID, errors.New("conflict")), false},
		{"refused by the admission", apierrors.NewForbidden(vpcs, alphaEID, errors.New("denied")), false},
	}
	for _, tt := range tests {
		if got := maybeSaved(tt.err); got != tt.want {
			t.Errorf("maybeSaved(%s) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestUpdateVPCWaitsForTheProject(t *testing.T) {
	setupUpdate(t, testVPC(alphaEID, "alpha"), testVPC(betaEID, "beta"))
	unlock, err := lockProject(t.Context(), testProject)
	if err != nil {
		t.Fatal(err)
	}
	update := func(ctx context.Context) error {
		return (&UpdateVPCInfo{Peerings: &[]PeeringInput{{Type: PeeringTypeInternal, VPC: "beta", Reciprocal: true}}}).UpdateVPC(ctx, testProject, alphaEID)
	}

	// The wait ends with the request
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := update(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("UpdateVPC() error = %v, want a timeout", err)
	}
	if n := len(getVPC(t, alphaEID).Spec.VpcPeerings); n != 0 {
		t.Errorf("alpha has %d peerings while another update runs", n)
	}
	// The other projects do not wait
	unlockOther, err := lockProject(t.Context(), "other")
	if err != nil {
		t.Fatal(err)
	}
	unlockOther()

	unlock()
	if err := update(t.Context()); err != nil {
		t.Errorf("UpdateVPC() error = %v once the other update is done", err)
	}
}

// TestUpdateVPCPeeringsIgnoresUnrelatedRoutes checks that the peerings can change despite routes that would be refused
// today, such as the ones of the main table or of a deleted subnet
func TestUpdateVPCPeeringsIgnoresUnrelatedRoutes(t *testing.T) {
	self := testVPC(alphaEID, "alpha")
	self.Spec.StaticRoutes = []*v1.StaticRoute{
		{CIDR: "1.2.3.4/32", NextHopIP: "10.0.0.10"},
		{CIDR: "1.2.3.5/32", NextHopIP: "10.9.0.10", RouteTable: "deleted"},
	}
	setupUpdate(t, self, testVPC(betaEID, "beta"))
	if err := (&UpdateVPCInfo{Peerings: &[]PeeringInput{{Type: PeeringTypeInternal, VPC: "beta"}}}).UpdateVPC(t.Context(), testProject, alphaEID); err != nil {
		t.Fatalf("UpdateVPC() error = %v", err)
	}
	if spec := getVPC(t, alphaEID).Spec; len(spec.VpcPeerings) != 1 || len(spec.StaticRoutes) != 2 {
		t.Errorf("alpha = %+v", spec)
	}
}

func TestUpdateVPCKeepsRouteFields(t *testing.T) {
	route := v1.StaticRoute{Policy: v1.PolicyDst, CIDR: "1.2.3.4/32", NextHopIP: "10.0.0.10", RouteTable: "rt1", ECMPMode: "ecmp", BfdID: "bfd"}
	self := testVPC(alphaEID, "alpha")
	self.Spec.StaticRoutes = []*v1.StaticRoute{&route}
	setupUpdate(t, self, testVPC(betaEID, "beta"))
	if err := (&UpdateVPCInfo{Peerings: &[]PeeringInput{{Type: PeeringTypeInternal, VPC: "beta"}}}).UpdateVPC(t.Context(), testProject, alphaEID); err != nil {
		t.Fatal(err)
	}
	if routes := getVPC(t, alphaEID).Spec.StaticRoutes; len(routes) != 1 || *routes[0] != route {
		t.Errorf("static routes = %+v, want %+v", routes, route)
	}
}
