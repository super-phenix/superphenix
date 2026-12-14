package cluster

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
)

// connectionData holds the credentials read from a cluster connection Secret.
type connectionData struct {
	bearerToken    string
	username       string
	password       string
	caData         []byte
	certData       []byte
	keyData        []byte
	insecure       bool
	serverName     string
	insecureDenied bool // the Secret asked for insecure=true but the operator does not allow it
}

// validate rejects Secrets asking for a disallowed insecure connection or holding no credentials.
func (c *connectionData) validate() error {
	if c.insecureDenied {
		return fmt.Errorf("%w: %s", errInvalidSecret, errInsecureDenied)
	}
	hasClientCert := len(c.certData) > 0 && len(c.keyData) > 0
	if c.bearerToken == "" && c.username == "" && c.password == "" && !hasClientCert {
		return fmt.Errorf("%w: secret must contain either a bearerToken, a username/password pair or certData/keyData", errInvalidSecret)
	}
	return nil
}

// argoCDConfig returns the "config" document of an ArgoCD cluster Secret.
func (c *connectionData) argoCDConfig() map[string]any {
	tls := map[string]any{}
	for key, value := range map[string][]byte{"caData": c.caData, "certData": c.certData, "keyData": c.keyData} {
		if len(value) > 0 {
			tls[key] = base64.StdEncoding.EncodeToString(value)
		}
	}
	if c.insecure {
		tls["insecure"] = true
	}
	if c.serverName != "" {
		tls["serverName"] = c.serverName
	}

	config := map[string]any{"tlsClientConfig": tls}
	for key, value := range map[string]string{"bearerToken": c.bearerToken, "username": c.username, "password": c.password} {
		if value != "" {
			config[key] = value
		}
	}
	return config
}

// reconcileArgoCDSecret ensures the secret used by ArgoCD to connect to the clusters is up to date
// with the connection configuration from the Cluster CRD.
//
// The Secret carries the operator finalizer, which only has to hold it while the Cluster is
// deleted. A Secret deleted while the Cluster is managed (e.g. to force its re-creation) is
// released, then re-created once gone: other finalizers may still hold it.
func (r *Reconciler) reconcileArgoCDSecret(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	err := r.applyArgoCDSecret(ctx, cluster)
	if !errors.Is(err, errSecretTerminating) {
		return err
	}
	gone, err := r.deleteArgoCDSecret(ctx, cluster)
	if err != nil {
		return err
	}
	if !gone {
		return fmt.Errorf("%w: waiting for the finalizers of other controllers to release %s before re-creating it",
			errSecretTerminating, argoCDSecretName(cluster))
	}
	return r.applyArgoCDSecret(ctx, cluster)
}

// applyArgoCDSecret creates or updates the ArgoCD cluster Secret. It returns errSecretTerminating,
// without writing, when the Secret is being deleted.
func (r *Reconciler) applyArgoCDSecret(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	log := logf.FromContext(ctx)

	// Only populate data for remote clusters. ArgoCD will create an "in-cluster" config
	// for the local cluster on which the operator and the management ArgoCD are deployed.
	if cluster.Spec.Connection.Mode != operatorv1alpha1.ConnectionModeRemote {
		log.Info("Skipping ArgoCD secret reconciliation for local cluster", "cluster", cluster.Name)
		return nil
	}

	// The secret used by ArgoCD to connect to the cluster.
	secretName := argoCDSecretName(cluster)
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretName,
			Namespace: r.OperatorNamespace,
		},
	}

	// Create or update the secret
	denied := false
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, secret, func() error {
		if secret.DeletionTimestamp != nil {
			return errSecretTerminating
		}
		if secret.Labels == nil {
			secret.Labels = make(map[string]string)
		}
		secret.Labels["argocd.argoproj.io/secret-type"] = "cluster"
		secret.Labels[version.ClusterLabel] = cluster.Name

		// Set ownership reference
		if err := controllerutil.SetControllerReference(cluster, secret, r.Scheme); err != nil {
			return err
		}
		// Keeps the Secret while the Cluster is deleted: with foreground deletion, the garbage
		// collector would otherwise delete it right away, before ArgoCD used it to clean up the
		// cluster. The Cluster deletion removes it last (deleteArgoCDSecret).
		controllerutil.AddFinalizer(secret, FinalizerName)

		// Prepare secret data
		data := make(map[string][]byte)
		data["name"] = []byte(cluster.Name)
		data["server"] = []byte(cluster.Spec.Connection.URL)

		// Fetch the connection secret to get credentials
		if cluster.Spec.Connection.SecretRef == nil {
			return fmt.Errorf("%w: connection.secretRef is required when Mode is Remote", errConfig)
		}
		connSecret := &corev1.Secret{}
		err := r.Get(ctx, cluster.Spec.Connection.SecretRef.Key(cluster.Namespace), connSecret)
		if err != nil {
			return err
		}

		connData := r.extractConnectionData(connSecret)
		denied = connData.insecureDenied
		if err := connData.validate(); err != nil {
			return err
		}

		configBytes, err := json.Marshal(connData.argoCDConfig())
		if err != nil {
			return err
		}
		data["config"] = configBytes

		secret.Data = data
		return nil
	})

	if err != nil {
		// An earlier reconcile may have registered this cluster with TLS verification disabled.
		// Remove the operator-owned registration so ArgoCD stops using it.
		if denied {
			if _, delErr := r.deleteArgoCDSecret(ctx, cluster); delErr != nil {
				return errors.Join(err, delErr)
			}
			log.Info("Removed ArgoCD connection secret because insecure connections are not allowed", "Secret.Name", secretName)
		}
		return err
	}

	log.Info("Successfully reconciled ArgoCD connection secret", "Secret.Name", secretName, "Secret.Namespace", r.OperatorNamespace)
	return nil
}

// extractConnectionData reads the connection credentials of a cluster Secret.
func (r *Reconciler) extractConnectionData(secret *corev1.Secret) *connectionData {
	str := func(key string) string { return strings.TrimSpace(string(secret.Data[key])) }
	data := &connectionData{
		bearerToken: str("bearerToken"),
		username:    str("username"),
		password:    str("password"),
		caData:      secret.Data["caData"],
		certData:    secret.Data["certData"],
		keyData:     secret.Data["keyData"],
		serverName:  str("serverName"),
	}
	if str("insecure") == "true" {
		data.insecure = r.AllowInsecureClusterConnections
		data.insecureDenied = !r.AllowInsecureClusterConnections
	}
	return data
}
