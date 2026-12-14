package cluster

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	kjson "k8s.io/apimachinery/pkg/util/json"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/kops/pkg/kubeconfig"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/klauspost/compress/zstd"
	"github.com/stmcginnis/gofish"
	"github.com/stmcginnis/gofish/schemas"
	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
	"github.com/super-phenix/superphenix/internal/superphenix-operator/version"
)

// Manufacturers, as reported by Redfish, whose BIOS can be configured for PXE boot.
const (
	manufacturerDell   = "Dell Inc."
	manufacturerLenovo = "Lenovo"
)

const (
	// TalosManagerApp is the ArgoCD Application name for the talos-manager chart.
	TalosManagerApp = "talos-manager"

	// LinkAliasTemplate is the template of a Talos LinkAlias.
	LinkAliasTemplate = "apiVersion: v1alpha1\nkind: LinkAliasConfig\nname: %s\nselector:\n  match: mac(link.permanent_addr) == \"%s\""

	// State of a TalosMachine resource when the machine is booting.
	TalosMachineStateBooting = "Booting"
)

// TalosManagerConfigurationSpec represents the values of the talos-manager chart.
type TalosManagerConfigurationSpec struct {
	PxeEnabled                   bool               `json:"pxeEnabled"`
	DhcpInterface                string             `json:"dhcpInterface"`
	PxeIpAddr                    string             `json:"pxeIpAddr"`
	ClusterName                  string             `json:"clusterName"`
	ClusterType                  string             `json:"clusterType"`
	ReconciliationMode           string             `json:"reconciliationMode"`
	ClusterNetwork               ClusterNetworkSpec `json:"clusterNetwork"`
	PublicNetwork                NetworkSpec        `json:"publicNetwork"`
	StorageNetwork               NetworkSpec        `json:"storageNetwork"`
	PodSubnets                   SubnetSpec         `json:"podSubnets"`
	ServiceSubnets               SubnetSpec         `json:"serviceSubnets"`
	ControlplaneIpv4             string             `json:"controlplaneIpv4"`
	ControlplaneIpv6             string             `json:"controlplaneIpv6"`
	ControlplanePort             int                `json:"controlplanePort"`
	ArgocdToken                  string             `json:"argocdToken"`
	TalosVersion                 string             `json:"talosVersion"`
	K8sVersion                   string             `json:"k8sVersion"`
	MachineGlobalOverrides       []any              `json:"machineGlobalOverrides"`
	MachineOverridesControlPlane []any              `json:"machineOverridesControlPlane"`
	MachineOverridesWorker       []any              `json:"machineOverridesWorker"`
	Nodes                        []NodeSpec         `json:"nodes"`
	Image                        ImageSpec          `json:"image"`
}

type ClusterNetworkSpec struct {
	Ipv4        string `json:"ipv4"`
	Ipv6        string `json:"ipv6"`
	CidrIpv4    int    `json:"cidrIpv4"`
	CidrIpv6    int    `json:"cidrIpv6"`
	VlanId      int    `json:"vlanId"`
	GatewayIpv4 string `json:"gatewayIpv4"`
	GatewayIpv6 string `json:"gatewayIpv6"`
	LinkMtu     int    `json:"linkMtu"`
}

type NetworkSpec struct {
	Ipv4     string `json:"ipv4"`
	Ipv6     string `json:"ipv6"`
	CidrIpv4 int    `json:"cidrIpv4"`
	CidrIpv6 int    `json:"cidrIpv6"`
	VlanId   int    `json:"vlanId"`
	LinkMtu  int    `json:"linkMtu"`
}

type SubnetSpec struct {
	Ipv4     string `json:"ipv4"`
	Ipv6     string `json:"ipv6"`
	CidrIpv4 int    `json:"cidrIpv4"`
	CidrIpv6 int    `json:"cidrIpv6"`
}

type NodeSpec struct {
	Hostname          string            `json:"hostname"`
	Type              string            `json:"type"`
	CpuArchitecture   string            `json:"cpuArchitecture"`
	PxeMacAddress     string            `json:"pxeMacAddress"`
	KernelCmdlineArgs string            `json:"kernelCmdlineArgs"`
	PxeSetup          bool              `json:"pxeSetup"`
	IpmiIpv4          string            `json:"ipmiIpv4"`
	IpmiUser          string            `json:"ipmiUser"`
	IpmiPassword      string            `json:"ipmiPassword"`
	PxeInterfaceName  string            `json:"pxeInterfaceName"`
	Interface         NodeInterfaceSpec `json:"interface"`
	InstallDisk       InstallDiskSpec   `json:"installDisk"`
	MachineOverrides  []any             `json:"machineOverrides"`
}

type NodeInterfaceSpec struct {
	Name               string             `json:"name"`
	ClusterNetwork     NodeNetworkAddress `json:"clusterNetwork"`
	PublicNetwork      NodeNetworkAddress `json:"publicNetwork"`
	StorageNetwork     NodeNetworkAddress `json:"storageNetwork"`
	UseVlan            bool               `json:"useVlan"`
	LacpBond           LacpBondSpec       `json:"lacpBond"`
	PhysicalMacAddress string             `json:"physicalMacAddress"`
}

type NodeNetworkAddress struct {
	Ipv4 string `json:"ipv4"`
	Ipv6 string `json:"ipv6"`
}

type LacpBondSpec struct {
	Enabled            bool                    `json:"enabled"`
	LacpRate           string                  `json:"lacpRate"`
	XmitHashPolicy     string                  `json:"xmitHashPolicy"`
	Miimon             int                     `json:"miimon"`
	Updelay            int                     `json:"updelay"`
	Downdelay          int                     `json:"downdelay"`
	LinkMtu            int                     `json:"linkMtu"`
	PhysicalInterfaces []LacpBondInterfaceSpec `json:"physicalInterfaces"`
}

type LacpBondInterfaceSpec struct {
	Name       string `json:"name"`
	MacAddress string `json:"macAddress"`
}

type InstallDiskSpec struct {
	Auto     bool   `json:"auto"`
	Selector string `json:"selector"`
}

type ImageSpec struct {
	PullPolicy string `json:"pullPolicy"`
}

// reconcileTalosManager creates or updates the ArgoCD Application for the talos-manager chart,
// which sets up PXE on nodes and generates a TalosCluster resource for talos-operator to manage the cluster.
func (r *Reconciler) reconcileTalosManager(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	log := logf.FromContext(ctx)

	if cluster.Spec.TalosManagerConfiguration == nil {
		return errors.New("talos-manager configuration is missing (spec.talosManagerConfiguration)")
	}

	// "Import" mode disables PXE from talos-manager.
	config := TalosManagerConfigurationSpec{
		PxeEnabled: cluster.Spec.TalosManagementMode != operatorv1alpha1.TalosManagementImport,
	}
	// Use k8s JSON unmarshaler (PreserveInts) so integer values like port numbers
	// decode as int64 — matching what the API server returns when reading the spec back.
	// Standard encoding/json decodes all numbers as float64, which causes a type mismatch
	// in CreateOrUpdate's DeepEqual check and triggers an infinite reconcile loop.
	if err := kjson.Unmarshal(cluster.Spec.TalosManagerConfiguration.Raw, &config); err != nil {
		return err
	}

	if cluster.Spec.TalosManagementMode == operatorv1alpha1.TalosManagementFull {
		// PXE-booted nodes get their initial network configuration from kernel command line
		// arguments, which need deterministic interface names (Talos LinkAliases).
		if err := r.injectLinkAliases(&config); err != nil {
			return err
		}
		// Set up PXE boot on nodes and reboot to PXE:
		if err := r.runPXEPhase(ctx, config, cluster); err != nil {
			return err
		}
	}

	// Converting config to a map by marshaling then unmarshaling:
	jconfig, err := kjson.Marshal(&config)
	if err != nil {
		return err
	}
	var values map[string]any
	if err := kjson.Unmarshal(jconfig, &values); err != nil {
		return err
	}

	name := talosManagerAppName(cluster)
	labels := map[string]string{version.ManagedLabel: "true", version.ClusterLabel: cluster.Name}
	if _, err := r.applyApplication(ctx, cluster, name, labels, r.buildTalosManagerAppSpec(values),
		// talos-manager deploys the TalosCluster that talos-operator manages the cluster's machines
		// from: only delete it with the Application when the user asked for the cluster's cleanup.
		lifecycleOf(cluster).CleanupOnDeletion); err != nil {
		log.Error(err, "Failed to reconcile talos-manager Application")
		return err
	}

	log.Info("Successfully reconciled talos-manager Application")
	return nil
}

// buildTalosManagerAppSpec creates the specs of the talos-manager application
func (r *Reconciler) buildTalosManagerAppSpec(vals map[string]any) map[string]any {
	return map[string]any{
		"project": "default",
		"source": map[string]any{
			"repoURL":        r.TalosManagerChartURL,
			"targetRevision": r.TalosManagerChartVersion,
			"chart":          "talos-manager",
			"helm": map[string]any{
				"valuesObject": vals,
			},
		},
		"destination": map[string]any{
			"name":      inClusterDestination,
			"namespace": r.OperatorNamespace,
		},
		"syncPolicy": map[string]any{
			"automated": map[string]any{
				"prune":    true,
				"selfHeal": true,
			},
		},
	}
}

// injectLinkAliases generates the Talos LinkAliases for all the nodes and injects them in the kernel command line arguments
func (r *Reconciler) injectLinkAliases(config *TalosManagerConfigurationSpec) error {
	for i, node := range config.Nodes {
		// Generate LinkAliases:
		linkAliases := ""
		if node.Interface.LacpBond.Enabled {
			for _, iface := range node.Interface.LacpBond.PhysicalInterfaces {
				linkAliases = fmt.Sprintf("%s\n---\n%s", linkAliases, fmt.Sprintf(LinkAliasTemplate, iface.Name, strings.ToLower(iface.MacAddress)))
			}
		} else {
			linkAliases = fmt.Sprintf(LinkAliasTemplate, node.Interface.Name, strings.ToLower(node.Interface.PhysicalMacAddress))
		}

		// Prepare LinkAliases for injection using the 'talos.config.inline' option.
		// This option takes a Talos configuration string compressed with zstd and encoded in base64.
		// zstd compression:
		var linkAliasesZstd bytes.Buffer
		writer, err := zstd.NewWriter(&linkAliasesZstd)
		if err != nil {
			return err
		}
		_, err = writer.Write([]byte(linkAliases))
		if err != nil {
			return err
		}
		if err = writer.Close(); err != nil {
			return err
		}
		// base64 encoding:
		linkAliasesFinal := fmt.Sprintf("talos.config.inline=%s", base64.StdEncoding.EncodeToString(linkAliasesZstd.Bytes()))

		// Prepend to the kernel command line arguments:
		config.Nodes[i].KernelCmdlineArgs = linkAliasesFinal
		if node.KernelCmdlineArgs != "" {
			config.Nodes[i].KernelCmdlineArgs += " " + node.KernelCmdlineArgs
		}
	}
	return nil
}

// pxeSetup configures IPMI of servers for PXE boot and reboots them to PXE
func (r *Reconciler) pxeSetup(ctx context.Context, config TalosManagerConfigurationSpec, cluster *operatorv1alpha1.Cluster) error {
	// Lists nodes that have already been set up:
	var doneList []string

	// Specifies whether there has been an update to the "done" list this time (if at least one node has been added or removed from the list):
	doneListUpdate := false

	// Only adding nodes that still exist to the up-to-date "done" list
	// in case some have been removed:
	if cluster.Status.PXESetupDone != nil {
		for _, done := range cluster.Status.PXESetupDone {
			if slices.ContainsFunc(config.Nodes, func(node NodeSpec) bool { return node.Hostname == done }) {
				doneList = append(doneList, done)
			} else {
				doneListUpdate = true
			}
		}
	} else {
		// "done" list is missing from status, so we fall back on TalosMachine resources
		// to check if nodes are already set up.
		// If a TalosMachine's status is not "Booting", then talos-operator is already handling it
		// so PXE is necessarily set up on this machine.
		talosMachines := &unstructured.UnstructuredList{}
		talosMachines.SetGroupVersionKind(schema.GroupVersionKind{
			Group:   "talos.alperen.cloud",
			Version: "v1alpha1",
			Kind:    "TalosMachine",
		})
		// We can ignore "IsNoMatchError" because it just means that talos-operator's CRDs are not installed
		// so machines are not handled by talos-operator yet:
		if err := r.List(ctx, talosMachines, client.InNamespace(cluster.Namespace)); err != nil && !meta.IsNoMatchError(err) {
			return err
		}
		for _, m := range talosMachines.Items {
			if clusterName, _, _ := unstructured.NestedString(m.Object, "spec", "controlPlaneRef", "name"); clusterName == cluster.Name {
				if state, _, _ := unstructured.NestedString(m.Object, "status", "state"); state != TalosMachineStateBooting {
					// TalosMachine's resource name isn't the same as the hostname
					// so we rely on the endpoint IP of this TalosMachine resource to find its hostname:
					var hostname string
					endpoint, _, _ := unstructured.NestedString(m.Object, "spec", "endpoint")
					for _, node := range config.Nodes {
						if node.Interface.ClusterNetwork.Ipv4 == endpoint {
							hostname = node.Hostname
						}
					}
					doneList = append(doneList, hostname)
					doneListUpdate = true
				}
			}
		}
	}

	// Updating Cluster's status to add nodes that have been set up (skip if no node has been added or removed from the list):
	saveDoneList := func() error {
		if !doneListUpdate {
			return nil
		}
		// Patch a copy: the patch response would overwrite the conditions this reconcile already set
		// in memory and has not written yet (syncStatus writes them after the Talos phase).
		patched := cluster.DeepCopy()
		patch := client.MergeFrom(cluster.DeepCopy())
		patched.Status.PXESetupDone = doneList
		if err := r.Status().Patch(ctx, patched, patch); err != nil {
			return err
		}
		cluster.Status.PXESetupDone = doneList
		return nil
	}

	// Setting up nodes:
	for _, node := range config.Nodes {
		// Skip node if PXE setup is not requested or if it is already set up:
		if node.PxeSetup && !slices.Contains(doneList, node.Hostname) {
			if err := r.pxeSetupNode(ctx, config, node); err != nil {
				// Record the nodes already set up (and rebooted), so the retry does not reboot them again.
				if saveErr := saveDoneList(); saveErr != nil {
					logf.FromContext(ctx).Error(saveErr, "Failed to record the nodes whose PXE setup is done")
				}
				return fmt.Errorf("PXE setup of node %s failed: %w", node.Hostname, err)
			}

			// Add this node to the "done" list:
			doneList = append(doneList, node.Hostname)
			doneListUpdate = true
		}
	}

	return saveDoneList()
}

// pxeSetupNode configures a single node's BIOS for PXE boot through its Redfish endpoint and
// reboots it. The Redfish session is closed when the function returns.
func (r *Reconciler) pxeSetupNode(ctx context.Context, config TalosManagerConfigurationSpec, node NodeSpec) error {
	log := logf.FromContext(ctx)

	// Connect to Redfish endpoint:
	c, err := gofish.Connect(gofish.ClientConfig{
		Endpoint: fmt.Sprintf("https://%s", node.IpmiIpv4),
		Username: node.IpmiUser,
		Password: node.IpmiPassword,
		Insecure: r.RedfishInsecureSkipVerify,
	})
	if err != nil {
		return err
	}
	defer c.Logout()

	// Get the System and BIOS objects and manufacturer name:
	systems, err := c.Service.Systems()
	if err != nil {
		return err
	}
	if len(systems) == 0 {
		return fmt.Errorf("no system found on Redfish endpoint %s", node.IpmiIpv4)
	}
	system := systems[0]
	bios, err := system.Bios()
	if err != nil {
		return err
	}
	manufacturer := system.Manufacturer

	// BIOS configuration for PXE:
	var pxePatch schemas.SettingsAttributes
	switch manufacturer {
	case manufacturerDell:
		pxePatch = schemas.SettingsAttributes{
			"BootMode":         "Uefi",
			"PxeDev1EnDis":     "Enabled",
			"PxeDev1Protocol":  "IPv4",
			"PxeDev1Interface": node.PxeInterfaceName,
		}
		if node.Interface.UseVlan {
			pxePatch["PxeDev1VlanEnDis"] = "Enabled"
			pxePatch["PxeDev1VlanId"] = config.ClusterNetwork.VlanId
		}
	case manufacturerLenovo:
		pxePatch = schemas.SettingsAttributes{
			"BootModes_SystemBootMode":            "UEFIMode",
			"NetworkStackSettings_NetworkStack":   "Enable",
			"NetworkStackSettings_IPv4PXESupport": "Enable",
		}
		if node.Interface.UseVlan {
			log.Info("WARNING: Setting up PXE VLAN automatically is not supported on these machines yet, it might need to be set up manually.",
				"manufacturer", manufacturer)
		}
	default:
		log.Info("WARNING: Setting up PXE automatically is not supported on these machines yet, it might need to be set up manually. Only next boot option will be set.",
			"manufacturer", manufacturer)
	}
	if pxePatch != nil {
		if err := bios.UpdateBiosAttributesApplyAt(pxePatch, schemas.OnResetSettingsApplyTime); err != nil {
			return err
		}
	}

	// Set next boot option to PXE:
	system.Boot.BootSourceOverrideEnabled = schemas.OnceBootSourceOverrideEnabled
	system.Boot.BootSourceOverrideTarget = schemas.PxeBootSource
	if err := system.SetBoot(&system.Boot); err != nil {
		return err
	}

	// Reboot if already on, else power on:
	resetType := schemas.ForceRestartResetType
	if system.PowerState == schemas.OffPowerState {
		resetType = schemas.OnResetType
	}
	if _, err := system.Reset(resetType); err != nil {
		return err
	}
	return nil
}

// generateConnectionSecret generates a connection secret for this cluster using the kubeconfig secret generated by talos-operator
func (r *Reconciler) generateConnectionSecret(ctx context.Context, cluster *operatorv1alpha1.Cluster) error {
	log := logf.FromContext(ctx)

	// Get talos-operator kubeconfig secret:
	kubeconfigSecret := &corev1.Secret{}
	err := r.Get(ctx, types.NamespacedName{Name: fmt.Sprintf("%s-kubeconfig", cluster.Name), Namespace: cluster.Namespace}, kubeconfigSecret)
	if err == nil {
		// Parse kubeconfig from secret data:
		var kcfg kubeconfig.KubectlConfig
		if err := kyaml.Unmarshal(kubeconfigSecret.Data["kubeconfig"], &kcfg); err != nil {
			return err
		}
		if len(kcfg.Clusters) == 0 || len(kcfg.Users) == 0 {
			return fmt.Errorf("kubeconfig secret %s/%s must contain at least one cluster and one user", kubeconfigSecret.Namespace, kubeconfigSecret.Name)
		}
		if len(kcfg.Clusters[0].Cluster.CertificateAuthorityData) == 0 {
			return fmt.Errorf("kubeconfig secret %s/%s has no certificate authority data", kubeconfigSecret.Namespace, kubeconfigSecret.Name)
		}

		// Generate the connection secret:
		if cluster.Spec.Connection.SecretRef == nil {
			return errors.New("connection secretRef is missing")
		}
		connKey := cluster.Spec.Connection.SecretRef.Key(cluster.Namespace)
		connSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: connKey.Name, Namespace: connKey.Namespace},
		}

		// Create or update the secret:
		_, err := controllerutil.CreateOrUpdate(ctx, r.Client, connSecret, func() error {
			// Prepare secret data:
			data := make(map[string]string)
			data["caData"] = string(kcfg.Clusters[0].Cluster.CertificateAuthorityData)
			data["certData"] = string(kcfg.Users[0].User.ClientCertificateData)
			data["keyData"] = string(kcfg.Users[0].User.ClientKeyData)
			// Never carry over a previously generated insecure flag: TLS is verified against the CA.
			delete(connSecret.Data, "insecure")
			connSecret.StringData = data
			return nil
		})
		if err != nil {
			return err
		}

		log.Info("Successfully created cluster connection secret")
	} else if apierrors.IsNotFound(err) {
		log.Info("talos-operator kubeconfig secret not found, cannot generate cluster connection secret yet")
	} else {
		log.Error(err, "Failed to create cluster connection secret")
		return err
	}

	return nil
}
