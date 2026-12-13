// Package metrics defines the operator's custom Prometheus metrics. They are registered on
// controller-runtime's registry, so they are served on the manager's metrics endpoint next to
// the built-in controller_runtime_* metrics.
package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	ctrl "sigs.k8s.io/controller-runtime"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

const namespace = "superphenix_operator"

// Reconcile results reported in the "result" label of ReconcileDuration.
const (
	ResultSuccess = "success"
	ResultError   = "error"
	ResultRequeue = "requeue"
)

var (
	// ReconcileDuration measures full Reconcile calls per controller and outcome. "requeue" means the
	// reconcile returned no error but asked to be retried early (it hit a recoverable failure).
	ReconcileDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "reconcile_duration_seconds",
		Help:      "Duration of Reconcile calls, by controller and result (success, error, requeue).",
		Buckets:   []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120},
	}, []string{"controller", "result"})

	// ClusterPhaseDuration measures each phase of the Cluster reconciliation.
	ClusterPhaseDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: namespace,
		Name:      "cluster_phase_duration_seconds",
		Help:      "Duration of each Cluster reconciliation phase (connection, talos, pxe, argo).",
		Buckets:   []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120},
	}, []string{"phase"})

	// ClusterReady is 1 when the Cluster's Ready condition is True, 0 otherwise.
	ClusterReady = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "cluster_ready",
		Help:      "Whether the Cluster's Ready condition is True (1) or not (0).",
	}, []string{"namespace", "cluster"})

	// ClusterReachable is 1 when the Cluster's Reachable condition is True, 0 otherwise.
	ClusterReachable = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "cluster_reachable",
		Help:      "Whether the operator can reach the Cluster's API server (1) or not (0).",
	}, []string{"namespace", "cluster"})

	// ClusterArgoCDLastSync is the time of the last finished sync of the cluster's root ArgoCD
	// Application. Sync lag is computed at query time: time() - this.
	ClusterArgoCDLastSync = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "cluster_argocd_last_sync_timestamp_seconds",
		Help:      "Unix time of the last finished sync of the Cluster's root ArgoCD Application.",
	}, []string{"namespace", "cluster"})
)

func init() {
	crmetrics.Registry.MustRegister(
		ReconcileDuration,
		ClusterPhaseDuration,
		ClusterReady,
		ClusterReachable,
		ClusterArgoCDLastSync,
	)
}

// ObserveReconcile records the duration and result (ResultSuccess, ResultRequeue or ResultError) of
// a Reconcile call started at start.
func ObserveReconcile(controller string, start time.Time, result string) {
	ReconcileDuration.WithLabelValues(controller, result).Observe(time.Since(start).Seconds())
}

// Result classifies a reconcile outcome for the "result" label.
//
// resync is the controller's normal periodic requeue interval (0 if it has none). A reconcile that
// returns no error but asks to run again sooner than that hit a recoverable failure and is
// reported as "requeue". Controllers that know the outcome explicitly can pass it to
// ObserveReconcile directly instead.
func Result(res ctrl.Result, err error, resync time.Duration) string {
	switch {
	case err != nil:
		return ResultError
	case res.Requeue: //nolint:staticcheck // Requeue is deprecated but still honoured by controller-runtime.
		return ResultRequeue
	case res.RequeueAfter > 0 && (resync == 0 || res.RequeueAfter < resync):
		return ResultRequeue
	default:
		return ResultSuccess
	}
}

// RegisterDatabaseConnected exports superphenix_operator_database_connected from connected,
// evaluated at scrape time, so connected must be cheap (e.g. a cached health check). Call it only
// when a database is configured, so that an operator running without one does not report a
// permanently disconnected database.
func RegisterDatabaseConnected(connected func() bool) error {
	return crmetrics.Registry.Register(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: namespace,
		Name:      "database_connected",
		Help:      "Whether the Superphenix database answered the operator's last health check (1) or not (0).",
	}, func() float64 {
		if connected() {
			return 1
		}
		return 0
	}))
}

// SetClusterHealth updates the per-cluster gauges.
func SetClusterHealth(ns, name string, ready, reachable bool) {
	ClusterReady.WithLabelValues(ns, name).Set(boolToFloat(ready))
	ClusterReachable.WithLabelValues(ns, name).Set(boolToFloat(reachable))
}

// SetClusterLastSync records the last finished sync of the cluster's root ArgoCD Application.
func SetClusterLastSync(ns, name string, t time.Time) {
	ClusterArgoCDLastSync.WithLabelValues(ns, name).Set(float64(t.Unix()))
}

// DeleteCluster drops every per-cluster series, so deleted clusters do not keep alerting.
func DeleteCluster(ns, name string) {
	labels := prometheus.Labels{"namespace": ns, "cluster": name}
	ClusterReady.Delete(labels)
	ClusterReachable.Delete(labels)
	ClusterArgoCDLastSync.Delete(labels)
}

func boolToFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
