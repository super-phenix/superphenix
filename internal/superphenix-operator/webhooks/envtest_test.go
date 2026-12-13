package webhooks

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
)

// TestAdmission runs an API server with the generated CRDs and the webhook configuration
// from config/webhook, and the webhook server of this package, then checks that invalid
// objects are rejected at apply time.
func TestAdmission(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set")
	}

	s := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(s))
	require.NoError(t, operatorv1alpha1.AddToScheme(s))

	env := &envtest.Environment{
		Scheme:                s,
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
		WebhookInstallOptions: envtest.WebhookInstallOptions{
			Paths: []string{filepath.Join("..", "..", "..", "config", "webhook")},
		},
	}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = env.Stop() })

	wio := env.WebhookInstallOptions
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:  s,
		Metrics: metricsserver.Options{BindAddress: "0"},
		WebhookServer: webhook.NewServer(webhook.Options{
			Host:    wio.LocalServingHost,
			Port:    wio.LocalServingPort,
			CertDir: wio.LocalServingCertDir,
		}),
	})
	require.NoError(t, err)
	require.NoError(t, SetupWithManager(mgr, Options{}))

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = mgr.Start(ctx) }()

	addr := net.JoinHostPort(wio.LocalServingHost, fmt.Sprint(wio.LocalServingPort))
	require.Eventually(t, func() bool {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", addr, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // test only
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 20*time.Second, 200*time.Millisecond, "webhook server did not start")

	c, err := client.New(cfg, client.Options{Scheme: s})
	require.NoError(t, err)

	const ns = "default"
	newCluster := func(name string) *operatorv1alpha1.Cluster {
		return &operatorv1alpha1.Cluster{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
			Spec: operatorv1alpha1.ClusterSpec{
				DeploymentTopology: operatorv1alpha1.DeploymentTopologyHyperconverged,
				Region:             "eu",
				AvailabilityZone:   "a",
				Connection:         &operatorv1alpha1.ClusterConnectionSpec{Mode: operatorv1alpha1.ConnectionModeLocal},
			},
		}
	}
	expectInvalid := func(t *testing.T, err error, contains string) {
		t.Helper()
		require.Error(t, err)
		assert.True(t, apierrors.IsInvalid(err), "expected Invalid, got %v", err)
		assert.Contains(t, err.Error(), contains)
	}

	t.Run("cluster remote connection", func(t *testing.T) {
		cl := newCluster("remote-no-secret")
		cl.Spec.Connection = &operatorv1alpha1.ClusterConnectionSpec{Mode: operatorv1alpha1.ConnectionModeRemote, URL: "https://x:6443"}
		expectInvalid(t, c.Create(ctx, cl), "secretRef is required when mode is Remote")

		cl = newCluster("remote-no-url")
		cl.Spec.Connection = &operatorv1alpha1.ClusterConnectionSpec{
			Mode: operatorv1alpha1.ConnectionModeRemote, SecretRef: &operatorv1alpha1.SecretReference{Name: "s"},
		}
		// A Remote cluster may wait for its URL (e.g. while talos-operator installs it).
		require.NoError(t, c.Create(ctx, cl))

		cl = newCluster("remote-empty-secret-name")
		cl.Spec.Connection = &operatorv1alpha1.ClusterConnectionSpec{
			Mode: operatorv1alpha1.ConnectionModeRemote, URL: "https://x:6443", SecretRef: &operatorv1alpha1.SecretReference{Name: ""},
		}
		expectInvalid(t, c.Create(ctx, cl), "spec.connection.secretRef.name")

		cl = newCluster("remote-ok")
		cl.Spec.Connection = &operatorv1alpha1.ClusterConnectionSpec{
			Mode: operatorv1alpha1.ConnectionModeRemote, URL: "https://x:6443", SecretRef: &operatorv1alpha1.SecretReference{Name: "s"},
		}
		require.NoError(t, c.Create(ctx, cl))

		local := newCluster("local-ok")
		require.NoError(t, c.Create(ctx, local))

		// Switching an existing Local cluster to Remote without credentials is rejected too.
		local.Spec.Connection.Mode = operatorv1alpha1.ConnectionModeRemote
		expectInvalid(t, c.Update(ctx, local), "secretRef is required when mode is Remote")
	})

	t.Run("cluster configuration must be an object", func(t *testing.T) {
		for _, field := range []string{"systemConfiguration", "talosManagerConfiguration"} {
			for _, raw := range []string{`"a string"`, `42`, `[1,2]`} {
				cl := newCluster("cfg-bad")
				js := &apiextensionsv1.JSON{Raw: []byte(raw)}
				if field == "systemConfiguration" {
					cl.Spec.SystemConfiguration = js
				} else {
					cl.Spec.TalosManagerConfiguration = js
				}
				expectInvalid(t, c.Create(ctx, cl), "spec."+field)
			}
		}

		cl := newCluster("cfg-ok")
		cl.Spec.SystemConfiguration = &apiextensionsv1.JSON{Raw: []byte(`{"a":{"b":[1,"x"]},"unknown":true}`)}
		cl.Spec.TalosManagerConfiguration = &apiextensionsv1.JSON{Raw: []byte(`{"nodes":[{"hostname":"n1"}]}`)}
		require.NoError(t, c.Create(ctx, cl))

		got := &operatorv1alpha1.Cluster{}
		require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(cl), got))
		assert.JSONEq(t, `{"a":{"b":[1,"x"]},"unknown":true}`, string(got.Spec.SystemConfiguration.Raw), "unknown fields must be preserved")
		assert.JSONEq(t, `{"nodes":[{"hostname":"n1"}]}`, string(got.Spec.TalosManagerConfiguration.Raw))
	})

	t.Run("cluster version downgrade via webhook", func(t *testing.T) {
		cl := newCluster("versioned")
		cl.Spec.Version = "1.2.0"
		require.NoError(t, c.Create(ctx, cl))

		cl.Spec.Version = "1.1.0"
		expectInvalid(t, c.Update(ctx, cl), "downgrading from 1.2.0 to 1.1.0")

		cl.Spec.Version = ""
		expectInvalid(t, c.Update(ctx, cl), "cannot be cleared")

		cl.Spec.Version = "1.3.0"
		require.NoError(t, c.Update(ctx, cl))
	})

	t.Run("organization and project IDs are immutable", func(t *testing.T) {
		org := &operatorv1alpha1.Organization{
			ObjectMeta: metav1.ObjectMeta{Name: "org", Namespace: ns},
			Spec:       operatorv1alpha1.OrganizationSpec{OrganizationID: "6ba7b810-9dad-41d1-80b4-00c04fd430c8"},
		}
		require.NoError(t, c.Create(ctx, org))
		org.Spec.Name = "renamed"
		require.NoError(t, c.Update(ctx, org), "other fields stay mutable")
		org.Spec.OrganizationID = "6ba7b811-9dad-41d1-80b4-00c04fd430c8"
		expectInvalid(t, c.Update(ctx, org), "organizationID is immutable")

		// Removing the spec would bypass the immutability rule.
		org.Spec.OrganizationID = "6ba7b810-9dad-41d1-80b4-00c04fd430c8"
		expectInvalid(t, c.Patch(ctx, org.DeepCopy(), client.RawPatch(types.MergePatchType, []byte(`{"spec":null}`))), "spec cannot be removed")
		// Restoring the same spec while updating metadata is allowed.
		restore := []byte(`{"metadata":{"labels":{"team":"a"}},"spec":{"organizationID":"6ba7b810-9dad-41d1-80b4-00c04fd430c8","name":"again"}}`)
		require.NoError(t, c.Patch(ctx, org, client.RawPatch(types.MergePatchType, restore)))
		assert.Equal(t, "again", org.Spec.Name)
		assert.Equal(t, "a", org.Labels["team"])

		// An Organization created without a spec (allowed before) can still have its finalizer removed.
		legacy := &operatorv1alpha1.Organization{ObjectMeta: metav1.ObjectMeta{
			Name: "legacy", Namespace: ns, Finalizers: []string{"operator.superphenix.net/finalizer"},
		}}
		require.NoError(t, c.Create(ctx, legacy))
		require.NoError(t, c.Delete(ctx, legacy))
		require.NoError(t, c.Patch(ctx, legacy, client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"finalizers":null}}`))))

		proj := &operatorv1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: "proj", Namespace: ns},
			Spec: operatorv1alpha1.ProjectSpec{
				ProjectID:       "6ba7b812-9dad-41d1-80b4-00c04fd430c8",
				OrganizationRef: operatorv1alpha1.OrganizationReference{Name: "org"},
			},
		}
		require.NoError(t, c.Create(ctx, proj))
		proj.Spec.Name = "renamed"
		require.NoError(t, c.Update(ctx, proj))
		proj.Spec.ProjectID = "6ba7b813-9dad-41d1-80b4-00c04fd430c8"
		expectInvalid(t, c.Update(ctx, proj), "projectID is immutable")
		expectInvalid(t, c.Patch(ctx, proj.DeepCopy(), client.RawPatch(types.MergePatchType, []byte(`{"spec":null}`))), "spec")
	})

	t.Run("project availability zones via webhook", func(t *testing.T) {
		proj := &operatorv1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: "proj-az", Namespace: ns},
			Spec: operatorv1alpha1.ProjectSpec{
				ProjectID:         "6ba7b814-9dad-41d1-80b4-00c04fd430c8",
				OrganizationRef:   operatorv1alpha1.OrganizationReference{Name: "org"},
				AvailabilityZones: []operatorv1alpha1.AvailabilityZoneReference{{Name: "local-ok"}, {Name: "missing-az"}},
			},
		}
		expectInvalid(t, c.Create(ctx, proj), "default/missing-az")

		proj.Spec.AvailabilityZones = []operatorv1alpha1.AvailabilityZoneReference{{Name: "local-ok"}}
		require.NoError(t, c.Create(ctx, proj))
	})
}
