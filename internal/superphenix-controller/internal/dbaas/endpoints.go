package dbaas

import (
	"context"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/informers"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/models/view"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/utils"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// listEndpoints returns the addresses of the SwitchLBRule the sfs-dbaas-postgresql chart renders for a database,
// followed by the ones on its EIP when external access is enabled.
func listEndpoints(ctx context.Context, namespace, effectiveId string) []view.DBaaSEndpoint {
	lb := findRendered(ctx, informers.SwitchLBRules, namespace, effectiveId)
	if lb == nil {
		return []view.DBaaSEndpoint{}
	}

	endpoints := unstructuredToEndpoints(lb)
	if eip := findRendered(ctx, informers.EIP, namespace, effectiveId); eip != nil {
		endpoints = append(endpoints, externalEndpoints(eip, endpoints)...)
	}

	return endpoints
}

// findRendered returns the SwitchLBRule or EIP of a database in the project.
func findRendered(ctx context.Context, resource, namespace, effectiveId string) *unstructured.Unstructured {
	log := logger.GetLogger(ctx)

	watcher, ok := informers.WatcherSet[resource]
	if !ok {
		log.Warn().Str("resource", resource).Msg("informer not initialized")
		return nil
	}

	// Cluster-scoped objects are cached by name.
	item, exists, err := watcher.GetByKey(RenderedPrefix + effectiveId)
	if err != nil {
		log.Err(err).Str("resource", resource).Msg("Failed to look up rendered object")
		return nil
	}
	if !exists {
		return nil
	}

	obj, ok := item.(*unstructured.Unstructured)
	if !ok || utils.CheckProjectLabel(obj, namespace) != nil {
		return nil
	}

	return obj
}

func clusterToResource(ctx context.Context, item *unstructured.Unstructured) view.DBaaS {
	cluster := unstructuredToCluster(item)
	endpoints := listEndpoints(ctx, item.GetNamespace(), item.GetName())
	return view.DBaaSToResource(cluster, endpoints)
}
