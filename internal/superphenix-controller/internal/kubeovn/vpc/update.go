package vpc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/informers"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/models/view"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/utils"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/pkg/config"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	v1 "github.com/kubeovn/kube-ovn/pkg/apis/kubeovn/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/util/retry"
)

const (
	DefaultIPv4LanIP = "0.0.0.0/0"
	DefaultIPv6LanIP = "::/0"

	// rollbackTimeout bounds the rollback of an update, which outlives its request
	rollbackTimeout = 30 * time.Second
)

type UpdateVPCInfo struct {
	// StaticRoutes replaces the static routes of the VPC, they are kept when absent
	StaticRoutes *[]view.StaticRoute `json:"staticRoutes"`
	// Peerings replaces the peerings of the VPC, they are kept when absent and all removed when empty.
	// No static route is added: route the traffic towards the next hop of the links with StaticRoutes
	Peerings *[]PeeringInput `json:"peerings"`
}

// projectLocks serializes the updates of the VPCs of a project (namespace -> chan struct{}). An update can write
// several VPCs and roll them back: it must not remove a peering that another update relies on meanwhile.
// It only covers this process, the controller runs with a single replica by default.
var projectLocks sync.Map

func lockProject(ctx context.Context, namespace string) (unlock func(), err error) {
	value, _ := projectLocks.LoadOrStore(namespace, make(chan struct{}, 1))
	lock, ok := value.(chan struct{})
	if !ok {
		return nil, fmt.Errorf("invalid lock of project %s", namespace)
	}
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (info *UpdateVPCInfo) UpdateVPC(ctx context.Context, namespace, name string) error {
	log := logger.GetLogger(ctx)
	unlock, err := lockProject(ctx, namespace)
	if err != nil {
		return err
	}
	defer unlock()

	vpc, err := config.KubeOvnClient.KubeovnV1().Vpcs().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		log.Err(err).Str("name", name).Msg("Failed to get VPC")
		return err
	}

	if err := utils.CheckProjectLabel(vpc, namespace); err != nil {
		log.Warn().Str("namespace", namespace).Str("name", name).Msg("VPC access denied")
		return err
	}

	if err := utils.IsEditAllowed(vpc.GetLabels()); err != nil {
		log.Error().Err(err).Any("info", info).Str("name", name).Msg("Edit not allowed on this resource")
		return err
	}

	original := vpc.DeepCopy()

	var planned []plannedPeering
	if info.Peerings != nil {
		planned, err = planPeerings(vpc, *info.Peerings, projectVPCs(namespace), subnetIDs(ctx, namespace, name))
		if err != nil {
			log.Warn().Err(err).Str("name", name).Msg("Invalid VPC peerings")
			return err
		}
		if err := applyPeerings(vpc, planned); err != nil {
			log.Error().Err(err).Str("name", name).Msg("Failed to apply VPC peerings")
			return err
		}
	}

	if info.StaticRoutes != nil {
		err = setStaticRoutes(ctx, vpc, namespace, name, *info.StaticRoutes)
	} else {
		err = checkKeptRoutes(vpc.Spec.StaticRoutes, peeringLinks(original), peeringLinks(vpc))
	}
	if err != nil {
		return err
	}

	if err := saveVPC(ctx, vpc); err != nil {
		if maybeSaved(err) {
			rollbackPeerings(ctx, original, vpc, nil)
		}
		return err
	}

	if declared, err := declareReciprocals(ctx, namespace, vpc.Name, planned); err != nil {
		log.Error().Err(err).Str("name", name).Msg("Failed to declare the reciprocal peerings, rolling back")
		rollbackPeerings(ctx, original, vpc, declared)
		return err
	}
	return nil
}

// checkKeptRoutes checks that the static routes kept by an update of the peerings still have their next hop: a
// peering cannot be removed or moved while a route goes through it. The other routes are not affected by the update.
func checkKeptRoutes(routes []*v1.StaticRoute, before, after []peeringLink) error {
	for _, route := range routes {
		if route != nil && isPeeringNextHop(before, route.NextHopIP, route.CIDR) && !isPeeringNextHop(after, route.NextHopIP, route.CIDR) {
			return validationErrorf("the static route %s goes through a peering that is removed or changed (%s), update the static routes too", route.CIDR, route.NextHopIP)
		}
	}
	return nil
}

// subnetIDs returns the effective IDs of the subnets of a VPC
func subnetIDs(ctx context.Context, namespace, vpcEID string) []string {
	subnets := listBatchSubnet(ctx, namespace, vpcEID)
	ids := make([]string, 0, len(subnets))
	for _, subnet := range subnets {
		ids = append(ids, subnet.Name)
	}
	return ids
}

// declareReciprocals declares the reciprocal internal peerings on their peers. It returns the peerings it
// declared, even on error, so that they can be rolled back.
func declareReciprocals(ctx context.Context, namespace, selfID string, planned []plannedPeering) ([]plannedPeering, error) {
	declared := make([]plannedPeering, 0, len(planned))
	for _, p := range planned {
		if !p.input.Reciprocal {
			continue
		}
		peer, err := config.KubeOvnClient.KubeovnV1().Vpcs().Get(ctx, p.peerID, metav1.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return declared, fmt.Errorf("failed to get VPC %s to declare the peering: %w", p.peerID, err)
		}
		if err != nil || utils.CheckProjectLabel(peer, namespace) != nil {
			return declared, validationErrorf("VPC %q not found in this project in this AZ", p.input.VPC)
		}
		// The peerings were planned with the VPCs of the informer, which can be late: check the peer again
		if err := checkAgainstPeer(selfID, p, peer); err != nil {
			return declared, validationErrorf("%v", err)
		}
		if findPeering(peer, selfID) != nil {
			continue
		}
		peering, stored := p.reciprocal(selfID)
		if err := addPeering(peer, peering, stored); err != nil {
			return declared, err
		}
		_, err = config.KubeOvnClient.KubeovnV1().Vpcs().Update(ctx, peer, metav1.UpdateOptions{})
		if err == nil || maybeSaved(err) {
			declared = append(declared, p)
		}
		if err != nil {
			return declared, fmt.Errorf("failed to declare the peering on VPC %s: %w", p.peerID, err)
		}
	}
	return declared, nil
}

// maybeSaved reports whether an object may have been saved despite the error of its update: there was no answer
// (timeout, canceled request) or a server error. The other errors are refusals.
func maybeSaved(err error) bool {
	var status apierrors.APIStatus
	return !errors.As(err, &status) || status.Status().Code >= http.StatusInternalServerError
}

// retryRollback retries a step of a rollback on conflicts and on errors that may be transient
func retryRollback(step func() error) error {
	return retry.OnError(retry.DefaultBackoff, func(err error) bool {
		return apierrors.IsConflict(err) || maybeSaved(err)
	}, step)
}

// rollbackPeerings undoes a failed update, best effort: the VPC goes back from written to original, and the
// peerings declared on the peers are removed. Anything changed since by another request is left alone.
func rollbackPeerings(ctx context.Context, original, written *v1.Vpc, declared []plannedPeering) {
	// The rollback must go on when the request is canceled, which can be the reason of the failure
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
	defer cancel()
	log := logger.GetLogger(ctx)

	// current is the VPC when it was left as it is, nil when it was restored or does not exist anymore
	var current *v1.Vpc
	err := retryRollback(func() error {
		current = nil
		vpc, err := config.KubeOvnClient.KubeovnV1().Vpcs().Get(ctx, original.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !sameNetworkConfig(vpc, written) {
			log.Warn().Str("name", original.Name).Msg("VPC differs from the failed update, its peerings and static routes are left as they are")
			current = vpc
			return nil
		}
		vpc.Spec.VpcPeerings = original.Spec.VpcPeerings
		vpc.Spec.StaticRoutes = original.Spec.StaticRoutes
		if raw, ok := original.Annotations[PeeringsAnnotation]; ok {
			if vpc.Annotations == nil {
				vpc.Annotations = map[string]string{}
			}
			vpc.Annotations[PeeringsAnnotation] = raw
		} else {
			delete(vpc.Annotations, PeeringsAnnotation)
		}
		_, err = config.KubeOvnClient.KubeovnV1().Vpcs().Update(ctx, vpc, metav1.UpdateOptions{})
		return err
	})
	if err != nil {
		// The VPC may still declare its peerings: keep both sides
		log.Error().Err(err).Str("name", original.Name).Msg("Failed to roll back the peerings of the VPC")
		return
	}

	for _, p := range declared {
		// The VPC was not rolled back and still declares this peering: keep both sides
		if current != nil && findPeering(current, p.peerID) != nil {
			continue
		}
		if err := undoReciprocal(ctx, original.Name, p); err != nil {
			log.Error().Err(err).Str("name", p.peerID).Msg("Failed to roll back the peering declared on the peer")
		}
	}
}

// undoReciprocal removes the peering declared on a peer by declareReciprocals, unless it was changed or is used
// by a static route since
func undoReciprocal(ctx context.Context, selfID string, p plannedPeering) error {
	peering, stored := p.reciprocal(selfID)
	return retryRollback(func() error {
		peer, err := config.KubeOvnClient.KubeovnV1().Vpcs().Get(ctx, p.peerID, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		found := findPeering(peer, selfID)
		if found == nil || *found != *peering || storedPeerings(peer)[selfID] != stored {
			return nil
		}
		for _, route := range peer.Spec.StaticRoutes {
			if route != nil && isPeeringNextHop([]peeringLink{p.link.mirror()}, route.NextHopIP, route.CIDR) {
				return nil
			}
		}
		if err := removePeering(peer, selfID); err != nil {
			return err
		}
		_, err = config.KubeOvnClient.KubeovnV1().Vpcs().Update(ctx, peer, metav1.UpdateOptions{})
		return err
	})
}

// sameNetworkConfig reports whether two versions of a VPC have the same peerings and static routes
func sameNetworkConfig(a, b *v1.Vpc) bool {
	samePeering := func(x, y *v1.VpcPeering) bool { return x == y || x != nil && y != nil && *x == *y }
	sameRoute := func(x, y *v1.StaticRoute) bool {
		if x == nil || y == nil {
			return x == y
		}
		rx, ry := *x, *y
		// Kube-OVN sets the default policy after the update
		rx.Policy, ry.Policy = cmp.Or(rx.Policy, v1.PolicyDst), cmp.Or(ry.Policy, v1.PolicyDst)
		return rx == ry
	}
	return a.Annotations[PeeringsAnnotation] == b.Annotations[PeeringsAnnotation] &&
		slices.EqualFunc(a.Spec.VpcPeerings, b.Spec.VpcPeerings, samePeering) &&
		slices.EqualFunc(a.Spec.StaticRoutes, b.Spec.StaticRoutes, sameRoute)
}

// updateVPC take a list of new staticRoutes and compare them with all default staticRoutes implemented by VpcNatGateway
func updateVPC(ctx context.Context, vpc *v1.Vpc, namespace, name string, staticRoutes []view.StaticRoute) error {
	if err := setStaticRoutes(ctx, vpc, namespace, name, staticRoutes); err != nil {
		return err
	}
	return saveVPC(ctx, vpc)
}

// setStaticRoutes validates the static routes and sets them on the VPC, with the ones of its NAT gateways
func setStaticRoutes(ctx context.Context, vpc *v1.Vpc, namespace, name string, staticRoutes []view.StaticRoute) error {
	log := logger.GetLogger(ctx)

	natGwSR, err := fetchNatGwStaticRoutes(ctx, namespace, name)
	if err != nil {
		log.Error().Err(err).Msg("Failed to fetch NatGW Static Routes")
		return err
	}

	// Fetch all subnet associated to this vpc
	subnets := listBatchSubnet(ctx, namespace, name)
	srList, err := parseStaticRoutes(ctx, subnets, staticRoutes, natGwSR, peeringLinks(vpc))
	if err != nil {
		log.Error().Err(err).Msg("Failed parse Static Routes")
		return err
	}

	// Update Static Routes
	vpc.Spec.StaticRoutes = srList
	return nil
}

// saveVPC updates the VPC on the Kubernetes cluster
func saveVPC(ctx context.Context, vpc *v1.Vpc) error {
	if _, err := config.KubeOvnClient.KubeovnV1().Vpcs().Update(ctx, vpc, metav1.UpdateOptions{}); err != nil {
		log := logger.GetLogger(ctx)
		log.Err(err).Str("name", vpc.Name).Any("vpc", vpc).Msg("Failed to update vpc")
		return err
	}
	return nil
}

// AddNatGateway update static routes to add the new Nat Gateway
//
// NB: We do not block updates to GitOps VPC in order to allow the Console to add a natGateway on a subnet link to the vpc
// This will cause the VPC to become unsynchronized with ArgoCD.
func AddNatGateway(ctx context.Context, namespace, vpcEID, lanIP, subnetEID string) error {
	log := logger.GetLogger(ctx)
	vpc, err := config.KubeOvnClient.KubeovnV1().Vpcs().Get(ctx, vpcEID, metav1.GetOptions{})
	if err != nil {
		log.Err(err).Str("name", vpcEID).Msg("Failed to get VPC")
	}

	staticRoutes := vpc.Spec.StaticRoutes

	// Add the new static route
	staticRoutes = append(staticRoutes, &v1.StaticRoute{
		Policy:     v1.PolicyDst,     //
		CIDR:       DefaultIPv4LanIP, // = 0.0.0.0/0 -> Everything
		NextHopIP:  lanIP,            // IP de la natGateway (lanIP)
		RouteTable: subnetEID,        // effective ID du subnet
	})

	staticRoutes = append(staticRoutes, &v1.StaticRoute{
		Policy:     v1.PolicyDst,     //
		CIDR:       DefaultIPv6LanIP, // = ::/0 -> Everything
		NextHopIP:  lanIP,            // IP de la natGateway (lanIP)
		RouteTable: subnetEID,        // effective ID du subnet
	})

	newSR := make([]view.StaticRoute, 0)
	for _, sr := range staticRoutes {
		newSR = append(newSR, view.StaticRoute{
			Policy:     sr.Policy,
			CIDR:       sr.CIDR,
			NextHopIP:  sr.NextHopIP,
			RouteTable: sr.RouteTable,
		})
	}

	return updateVPC(ctx, vpc, namespace, vpcEID, newSR)
}

// RemoveNatGateway update static routes to remove a specific Nat Gateway
func RemoveNatGateway(ctx context.Context, vpcEID, subnetEID, lanIP string) error {
	log := logger.GetLogger(ctx)
	vpc, err := config.KubeOvnClient.KubeovnV1().Vpcs().Get(ctx, vpcEID, metav1.GetOptions{})
	if err != nil {
		log.Err(err).Str("name", vpcEID).Msg("Failed to get VPC")
	}

	var newStaticRoutes []*v1.StaticRoute
	for _, rs := range vpc.Spec.StaticRoutes {
		if rs.Policy == v1.PolicyDst &&
			(rs.CIDR == DefaultIPv6LanIP || rs.CIDR == DefaultIPv4LanIP) &&
			rs.NextHopIP == lanIP &&
			rs.RouteTable == subnetEID {
			// This match with default ipV4 and ipV6 static routes
			// We do not want them
			continue
		} else {
			newStaticRoutes = append(newStaticRoutes, rs)
		}
	}
	vpc.Spec.StaticRoutes = newStaticRoutes

	// Update the VPC on the Kubernetes cluster
	if _, err := config.KubeOvnClient.KubeovnV1().Vpcs().Update(ctx, vpc, metav1.UpdateOptions{}); err != nil {
		log.Err(err).Str("name", vpcEID).Any("vpc", vpc).Msg("Failed to update vpc")
		return err
	}

	return nil
}

func listBatchSubnet(ctx context.Context, namespace string, vpcEID string) []view.SubnetView {
	log := logger.GetLogger(ctx)
	list := informers.WatcherSet[informers.Subnet].List()
	subnets := make([]view.SubnetView, 0)

	for _, item := range list {
		subnet := item.(*unstructured.Unstructured)
		specVpc, found, err := unstructured.NestedString(subnet.Object, "spec", "vpc")
		if err != nil {
			log.Warn().Err(err).Str("subnet", subnet.GetName()).Msg("error reading spec.vpc from subnet")
			continue
		}
		if !found {
			log.Warn().Str("subnet", subnet.GetName()).Msg("spec.vpc not found in subnet")
			continue
		}
		if specVpc == vpcEID && subnet.GetLabels()[spxId.SpxLabelProjectID] == namespace {
			subnetView := view.UnstructuredSubnetToView(subnet, false)
			subnets = append(subnets, subnetView)
		}
	}
	return subnets
}
