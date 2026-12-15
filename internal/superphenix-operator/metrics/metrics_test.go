package metrics

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	ctrl "sigs.k8s.io/controller-runtime"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

func TestResult(t *testing.T) {
	const resync = 5 * time.Minute
	tests := []struct {
		name   string
		res    ctrl.Result
		err    error
		resync time.Duration
		want   string
	}{
		{"done", ctrl.Result{}, nil, resync, ResultSuccess},
		{"periodic resync", ctrl.Result{RequeueAfter: resync}, nil, resync, ResultSuccess},
		{"early retry", ctrl.Result{RequeueAfter: time.Minute}, nil, resync, ResultRequeue},
		{"retry without resync period", ctrl.Result{RequeueAfter: 30 * time.Second}, nil, 0, ResultRequeue},
		{"error wins", ctrl.Result{RequeueAfter: time.Minute}, errors.New("boom"), resync, ResultError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Result(tt.res, tt.err, tt.resync); got != tt.want {
				t.Fatalf("Result() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestObserveReconcile(t *testing.T) {
	ReconcileDuration.Reset()
	start := time.Now()
	ObserveReconcile("test", start, ResultSuccess)
	ObserveReconcile("test", start, ResultSuccess)
	ObserveReconcile("test", start, ResultError)

	if n := testutil.CollectAndCount(ReconcileDuration); n != 2 {
		t.Fatalf("series = %d, want 2 (success, error)", n)
	}
}

func TestClusterGaugesLifecycle(t *testing.T) {
	SetClusterHealth("ns", "c", true, false)
	SetClusterLastSync("ns", "c", time.Unix(1700000000, 0))

	if got := testutil.ToFloat64(ClusterReady.WithLabelValues("ns", "c")); got != 1 {
		t.Errorf("ready = %v, want 1", got)
	}
	if got := testutil.ToFloat64(ClusterReachable.WithLabelValues("ns", "c")); got != 0 {
		t.Errorf("reachable = %v, want 0", got)
	}
	if got := testutil.ToFloat64(ClusterArgoCDLastSync.WithLabelValues("ns", "c")); got != 1700000000 {
		t.Errorf("last sync = %v, want 1700000000", got)
	}

	DeleteCluster("ns", "c")
	for name, n := range map[string]int{
		"cluster_ready":     testutil.CollectAndCount(ClusterReady),
		"cluster_reachable": testutil.CollectAndCount(ClusterReachable),
		"last_sync":         testutil.CollectAndCount(ClusterArgoCDLastSync),
	} {
		if n != 0 {
			t.Errorf("%s series after delete = %d, want 0", name, n)
		}
	}
}

func TestAPIReachableGauge(t *testing.T) {
	// Register into a test-local registry so repeated runs (-count=N) do not hit AlreadyRegistered.
	orig := crmetrics.Registry
	crmetrics.Registry = prometheus.NewRegistry()
	t.Cleanup(func() { crmetrics.Registry = orig })

	connected := false
	if err := RegisterAPIReachable(func() bool { return connected }); err != nil {
		t.Fatal(err)
	}
	const name = "superphenix_operator_api_reachable"
	expect := func(v string) {
		t.Helper()
		want := "# HELP " + name + " Whether the Superphenix API admin server answered the operator's last health check with its admin secret (1) or not (0).\n" +
			"# TYPE " + name + " gauge\n" + name + " " + v + "\n"
		if err := testutil.GatherAndCompare(crmetrics.Registry, strings.NewReader(want), name); err != nil {
			t.Fatal(err)
		}
	}
	expect("0")
	connected = true
	expect("1")
}
