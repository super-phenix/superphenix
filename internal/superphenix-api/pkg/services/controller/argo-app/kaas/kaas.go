package kaas

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/argo"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"
	"github.com/super-phenix/superphenix/pkg/utils/validation"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	// Use v2 because v3 indent with 4 spaces instead of 2
	"gopkg.in/yaml.v2"

	"github.com/argoproj/argo-cd/v3/pkg/apis/application/v1alpha1"
	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/api/resource"
	k8svalidation "k8s.io/apimachinery/pkg/util/validation"
)

var nodeGroupNameRegex = regexp.MustCompile("^[a-zA-Z0-9]([-a-zA-Z0-9]*[a-zA-Z0-9])?$")

// parseSubnetId validates the subnet reference of a node group. It is the
// subnet local ID, a UUID, and it ends up in the rendered VM manifests
// (annotation key and multus network name), so anything else is refused.
// The canonical form is returned.
func parseSubnetId(id string) (string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed == uuid.Nil || len(id) != 36 {
		return "", fmt.Errorf("invalid subnet id %q: a subnet local ID (UUID) is expected", id)
	}
	return parsed.String(), nil
}

// azDomainValues returns the configured azDomains map, or nil when empty.
func azDomainValues(cfg map[string]any) map[string]any {
	if len(cfg) == 0 {
		return nil
	}
	return cfg
}

// essentialsRevision keeps the old revision and increments it when the essentials job must rerun:
// changed essentials values, renamed cluster, or a requested revision above the old one.
func essentialsRevision(spec EssentialsSpec, oldSpec *KaaSSpec) int {
	if oldSpec == nil {
		return 1
	}
	old := oldSpec.KaasEssentials
	revision := max(old.Revision, 1)
	if spec.CorednsValues != old.CorednsValues ||
		spec.CiliumValues != old.CiliumValues ||
		spec.MetricsServerValues != old.MetricsServerValues ||
		spec.ClusterFriendlyName != old.ClusterFriendlyName ||
		spec.Revision > old.Revision {
		revision++
	}
	return revision
}

// CreateKaaSAppValues generates the Helm values YAML for a KaaS application.
func CreateKaaSAppValues(ctx context.Context, localId, location string, spec KaaSSpec, kaasConfig KaaSConfig, oldSpec *KaaSSpec) (string, []string, error) {
	log := logger.GetLogger(ctx)

	//Validation part
	if len(spec.Groups) > maxnodeGroup {
		log.Error().Any("spec", spec).Msgf("Too many node groups, limit %d found %d", maxnodeGroup, len(spec.Groups))
		return "", nil, fmt.Errorf("too many node groups, limit %d found %d", maxnodeGroup, len(spec.Groups))
	}

	if !slices.Contains(CpNetworkPolicies, spec.CPNetPol) {
		log.Error().Any("spec", spec).Msgf("control plane network policy is not a valid value : %s", spec.CPNetPol)
		return "", nil, fmt.Errorf("control plane network policy is not a valid value : %s", spec.CPNetPol)

	}

	if !slices.Contains(WorkersNetworkPolicies, spec.WorkersNetPol) {
		log.Error().Any("spec", spec).Msgf("workers network policy is not a valid value : %s", spec.WorkersNetPol)
		return "", nil, fmt.Errorf("workers network policy is not a valid value : %s", spec.WorkersNetPol)
	}

	mapGroupToRemove := make(map[int]string)
	if oldSpec != nil {
		for i, group := range oldSpec.Groups {
			mapGroupToRemove[i] = group.Name
		}
	}

	instances := make(map[string]Instance)
	for _, group := range spec.Groups {
		if err := validateNodeGroupName(group.Name); err != nil {
			log.Error().Any("spec", spec).Err(err).Msg("Invalid node group name")
			return "", nil, err
		}

		if group.Replicas < minReplicas || group.Replicas > maxReplicas {
			log.Error().Any("spec", spec).Msgf("Replicas count value (%d) must be between %d and %d for group '%s'", group.Replicas, minReplicas, maxReplicas, group.Name)
			return "", nil, fmt.Errorf("replicas count value (%d) must be between %d and %d for group '%s'", group.Replicas, minReplicas, maxReplicas, group.Name)
		}

		// Canonical memory, so the comparison with oldSpec below ignores how the size is written.
		memory, err := validation.ValidateComputeSize(group.Cpu, group.Memory)
		if err != nil {
			log.Error().Err(err).Any("group", group).Msg("Invalid node group compute size")
			return "", nil, err
		}
		group.Memory = memory.String()

		// Subnet references end up in the rendered manifests: only canonical subnet local IDs
		// are accepted. Normalizing them here also keeps the comparison with oldSpec below
		// independent of how the UUID is written.
		subnets := make([]GroupSubnet, len(group.Subnets))
		for i, subnet := range group.Subnets {
			subnetId, err := parseSubnetId(subnet.Id)
			if err != nil {
				log.Error().Err(err).Str("group", group.Name).Msg("Invalid node group subnet")
				return "", nil, err
			}
			subnet.Id = subnetId
			subnets[i] = subnet
		}
		group.Subnets = subnets

		// Groups have a version starting at 1. When updating, each group is matched by name
		// against oldSpec: if unchanged the version is kept, otherwise it is incremented.
		// Unmatched groups in oldSpec are tracked in mapGroupToRemove for cleanup.
		group.Version = 1
		if oldSpec != nil {
			for i, oldGroup := range oldSpec.Groups {
				if oldGroup.Name == group.Name {
					delete(mapGroupToRemove, i)
					if isSameGroup(group, oldGroup) {
						group.Version = oldGroup.Version
					} else {
						group.Version = oldGroup.Version + 1
					}
					break
				}
			}
		}

		var interfaces []Interface
		sort.Slice(subnets, func(i, j int) bool {
			return subnets[i].Order < subnets[j].Order
		})
		for _, subnet := range subnets {
			interfaces = append(interfaces, Interface{Subnet: subnet.Id})
		}

		err = parseNodeGroup(instances, group, interfaces, kaasConfig.GpuClasses)
		if err != nil {
			log.Error().Err(err).
				Str("localId", localId).
				Any("spec", spec).
				Any("group", group).
				Msg("Failed to parse node group")
			return "", nil, err
		}
	}

	//// KaaS Essentials
	storageClasses := make(map[string]StorageClass)
	for i, class := range kaasConfig.StorageClasses {
		storageClasses[class.Shortname] = StorageClass{
			IsDefaultClass: i == 0,
			TenantClass:    class.Shortname,
			InfraClass:     class.Shortname,
		}
	}

	essentialsValues := EssentialsValues{}

	if spec.KaasEssentials.CorednsValues != "" ||
		spec.KaasEssentials.CiliumValues != "" ||
		spec.KaasEssentials.MetricsServerValues != "" {

		var corednsInterface interface{}
		if spec.KaasEssentials.CorednsValues != "" {
			if err := yaml.Unmarshal([]byte(spec.KaasEssentials.CorednsValues), &corednsInterface); err != nil {
				log.Error().Err(err).Msg("Failed to unmarshal coredns values")
				return "", nil, fmt.Errorf("failed to unmarshal coredns values: %w", err)
			}
		}

		var ciliumInterface interface{}
		if spec.KaasEssentials.CiliumValues != "" {
			if err := yaml.Unmarshal([]byte(spec.KaasEssentials.CiliumValues), &ciliumInterface); err != nil {
				log.Error().Err(err).Msg("Failed to unmarshal cilium values")
				return "", nil, fmt.Errorf("failed to unmarshal cilium values: %w", err)
			}
		}

		var metricsServerInterface interface{}
		if spec.KaasEssentials.MetricsServerValues != "" {
			if err := yaml.Unmarshal([]byte(spec.KaasEssentials.MetricsServerValues), &metricsServerInterface); err != nil {
				log.Error().Err(err).Msg("Failed to unmarshal metrics server values")
				return "", nil, fmt.Errorf("failed to unmarshal metrics server values: %w", err)
			}
		}
		essentialsValues = EssentialsValues{
			Coredns:       corednsInterface,
			Cilium:        ciliumInterface,
			MetricsServer: metricsServerInterface,
		}
	}

	kaasEsssentials := Essentials{
		ClusterFriendlyName: spec.KaasEssentials.ClusterFriendlyName,
		Revision:            essentialsRevision(spec.KaasEssentials, oldSpec),
		StorageClasses:      storageClasses,
		SnapshotClasses:     storageClasses, // StorageClass always match with SnapshotClass
		Values:              essentialsValues,
	}

	// Post Install Chart Validation
	pic := PostInstallChart{}
	if spec.PostInstallChart.ChartName != "" ||
		spec.PostInstallChart.ChartVersion != "" ||
		spec.PostInstallChart.RepoUrl != "" {

		if err := validatePostInstallChart(spec.PostInstallChart); err != nil {
			log.Error().Err(err).Msg("Invalid post install chart")
			return "", nil, err
		}

		pic.Revision = 1
		pic.RepoUrl = spec.PostInstallChart.RepoUrl
		pic.ChartName = spec.PostInstallChart.ChartName
		pic.ChartVersion = spec.PostInstallChart.ChartVersion
		pic.Namespace = spec.PostInstallChart.Namespace

		var values interface{}
		if spec.PostInstallChart.Values != "" {
			if err := yaml.Unmarshal([]byte(spec.PostInstallChart.Values), &values); err != nil {
				log.Error().Err(err).Msg("Failed to unmarshal post install chart values")
				return "", nil, fmt.Errorf("failed to unmarshal post install chart values: %w", err)
			}
		}
		pic.Values = values

		if oldSpec != nil {
			if oldSpec.PostInstallChart.ChartName == spec.PostInstallChart.ChartName &&
				oldSpec.PostInstallChart.ChartVersion == spec.PostInstallChart.ChartVersion &&
				oldSpec.PostInstallChart.RepoUrl == spec.PostInstallChart.RepoUrl &&
				oldSpec.PostInstallChart.Namespace == spec.PostInstallChart.Namespace &&
				oldSpec.PostInstallChart.Values == spec.PostInstallChart.Values {
				pic.Revision = oldSpec.PostInstallChart.Revision
			} else {
				pic.Revision = oldSpec.PostInstallChart.Revision + 1
			}
		}

	}

	// upgrading a cluster and activating/deactivating the dedicated datastore at the same time is not handled by Kamaji
	if oldSpec != nil && spec.ControlPlane.DataStore.Dedicated != oldSpec.ControlPlane.DataStore.Dedicated &&
		spec.KubeVersion != oldSpec.KubeVersion {
		log.Error().Msg("Cannot change kubeversion and activating/deactivating dedicated datastore store due to Kamaji limitation")
		return "", nil, fmt.Errorf("cannot change kubeversion and activating/deactivating dedicated datastore store")
	}

	// Disaster recovery (PRA): a dedicated control plane datastore (etcd).
	var dataStore *DataStore
	if spec.ControlPlane.DataStore.Dedicated {
		if !kubeVersionAtLeast(spec.KubeVersion, dataStoreMinMajor, dataStoreMinMinor) {
			log.Error().Str("kubeVersion", spec.KubeVersion).Msgf("Disaster recovery requires Kubernetes >= %d.%d", dataStoreMinMajor, dataStoreMinMinor)
			return "", nil, fmt.Errorf("disaster recovery requires Kubernetes >= %d.%d", dataStoreMinMajor, dataStoreMinMinor)
		}
		storageClassName := spec.ControlPlane.DataStore.StorageClassName
		if storageClassName == "" {
			if len(kaasConfig.StorageClasses) == 0 {
				log.Error().Msg("Disaster recovery enabled but no storage classes are configured")
				return "", nil, fmt.Errorf("disaster recovery requires at least one configured storage class")
			}
			storageClassName = kaasConfig.StorageClasses[0].Shortname // default = first, mirrors essentials
		}

		storage := spec.ControlPlane.DataStore.Storage
		if storage <= 0 {
			storage = defaultDataStoreStorageGi
		}

		if storage > maxStorageGiB {
			log.Error().Int("storage", storage).Msg("Disaster recovery storage too large")
			return "", nil, fmt.Errorf("disaster recovery storage (%dGi) must not exceed %dGi", storage, maxStorageGiB)
		}

		// PVC-backed storage cannot be shrunk.
		if oldSpec != nil && oldSpec.ControlPlane.DataStore.Dedicated {
			oldStorage := oldSpec.ControlPlane.DataStore.Storage
			if oldStorage <= 0 {
				oldStorage = defaultDataStoreStorageGi
			}
			if storage < oldStorage {
				log.Error().Int("oldStorage", oldStorage).Int("newStorage", storage).Msg("Disaster recovery storage cannot be reduced")
				return "", nil, fmt.Errorf("disaster recovery storage cannot be reduced (current %dGi, requested %dGi)", oldStorage, storage)
			}
		}

		q, err := resource.ParseQuantity(fmt.Sprintf(quantityFormat, storage))
		if err != nil {
			log.Error().Err(err).Int("storage", storage).Msg("Invalid datastore storage size")
			return "", nil, fmt.Errorf("invalid datastore storage size: %w", err)
		}

		dataStore = &DataStore{
			Dedicated:        true,
			StorageClassName: storageClassName,
			Storage:          q.String(),
		}
	}

	valuesObj := Values{
		AzDomains: azDomainValues(config.Global.ProductsConfig.ArgoApp.Kubernetes.AzDomains),
		Clusters: map[string]Cluster{
			localId: {
				Name:        localId,
				Location:    location,
				KubeVersion: spec.KubeVersion,
				ControlPlane: ControlPlane{
					DataStore: dataStore,
					Network: struct {
						DefaultPolicies string `yaml:"defaultPolicies,omitempty"`
						Fqdn            string `yaml:"fqdn,omitempty"`
					}{DefaultPolicies: spec.CPNetPol},
				},
				Workers: Workers{
					Instances: instances,
					Network: struct {
						DefaultPolicies string `yaml:"defaultPolicies,omitempty"`
					}{DefaultPolicies: spec.WorkersNetPol},
				},
				PostInstallChart: pic,
				KaaSEssentials:   kaasEsssentials,
			},
		},
	}
	valuesBytes, err := yaml.Marshal(valuesObj)
	if err != nil {
		return "", nil, err
	}

	groupToRemove := make([]string, 0)
	for _, s := range mapGroupToRemove {
		groupToRemove = append(groupToRemove, s)
	}

	return string(valuesBytes[:]), groupToRemove, nil
}

// helmKeyEscaper escapes the characters helm --set splits a key on.
var helmKeyEscaper = strings.NewReplacer(`\`, `\\`, `.`, `\.`, `,`, `\,`, `[`, `\[`, `=`, `\=`)

// CreateArgoApp builds the ArgoCD application body for a KaaS deployment
// rendering chart.
func CreateArgoApp(
	ctx context.Context, localId string, az config.AZConfig, spec KaaSSpec, metadata spxId.Metadata,
	kaasConfig KaaSConfig, oldSpec *KaaSSpec, chart config.RepoArgoAppConfig,
) (argo.CreateAppInfo, []string, error) {
	log := logger.GetLogger(ctx)
	values, gtr, err := CreateKaaSAppValues(ctx, localId, az.Code, spec, kaasConfig, oldSpec)
	if err != nil {
		log.Err(err).Msg("Failed to create app values")
		return argo.CreateAppInfo{}, nil, fmt.Errorf("failed to create app values: %w", err)
	}

	var helmParams strings.Builder
	helmParams.WriteString(fmt.Sprintf("--set location=%s  --set organizationID=%s  --set projectID=%s", az.Code, metadata.OrgId, metadata.ProjectId))
	for _, class := range kaasConfig.StorageClasses {
		helmParams.WriteString(fmt.Sprintf("  --set storageClassMapping.%s=%s", helmKeyEscaper.Replace(class.Shortname), class.Fullname))
	}
	for _, class := range kaasConfig.GpuClasses {
		fmt.Fprintf(&helmParams, "  --set deviceMapping.%s=%s", helmKeyEscaper.Replace(class.Name), class.DeviceName)
	}

	appName := fmt.Sprintf("%s-%s", KaasPrefix, metadata.GetResourceEffectiveID())

	return argo.CreateAppInfo{
		Metadata: metadata,
		General: argo.AppGeneral{
			AppName:     appName,
			Destination: az.Destination,
		},
		Spec: argo.AppSpec{
			Source: argo.AppSource{
				RepoURL:        chart.RepoURL,
				TargetRevision: chart.TargetRevision,
				Chart:          chart.Chart,
				Path:           chart.Path,
				Plugin: v1alpha1.ApplicationSourcePlugin{
					Name: "uuidv5",
					Env: v1alpha1.Env{
						{Name: "RELEASE", Value: appName},
						{Name: "HELM_PARAMS", Value: helmParams.String()},
						{Name: "HELM_VALUES", Value: values},
					},
				},
			},
			IgnoreDifferences: ignoreDifferences,
		},
	}, gtr, nil
}

// validateGpus checks the GPU classes requested for a node group against the
// classes of the AZ.
func validateGpus(group Group, gpuClasses []GpuClassMapping) error {
	if len(group.Gpu) > maxGpusPerWorker {
		return &GpuError{Group: group.Name, Reason: fmt.Sprintf("%d gpus requested, at most %d allowed", len(group.Gpu), maxGpusPerWorker)}
	}
	for _, gpu := range group.Gpu {
		if gpu.Device == "" {
			return &GpuError{Group: group.Name, Reason: "empty class"}
		}
		if !slices.ContainsFunc(gpuClasses, func(c GpuClassMapping) bool { return c.Name == gpu.Device }) {
			return &GpuError{Group: group.Name, Reason: fmt.Sprintf("unknown class %q", gpu.Device)}
		}
	}
	return nil
}

// GpuError is a node group GPU request rejected by validateGpus.
type GpuError struct {
	Group  string
	Reason string
}

func (e *GpuError) Error() string {
	return fmt.Sprintf("invalid gpu for node group %q: %s", e.Group, e.Reason)
}

// parseNodeGroup validates a node group and adds it to the instances map.
func parseNodeGroup(instances map[string]Instance, group Group, interfaces []Interface, gpuClasses []GpuClassMapping) error {
	if group.Version < 0 {
		return fmt.Errorf("version must be equals or greater than 0")
	}

	if group.BootDiskSize < 1 || group.BootDiskSize > maxStorageGiB {
		return fmt.Errorf("boot disk size (%d GiB) must be between 1 and %d GiB", group.BootDiskSize, maxStorageGiB)
	}
	if err := validateNodeRole(group.NodeRole); err != nil {
		return err
	}
	if _, exists := instances[group.Name]; exists {
		return &NodeGroupNameError{Name: group.Name, Reason: "duplicate node group name"}
	}

	storage := resource.MustParse(fmt.Sprintf(quantityFormat, group.BootDiskSize))

	if err := validateGpus(group, gpuClasses); err != nil {
		return err
	}

	instances[group.Name] = Instance{
		Deployment: Deployment{
			Replicas: group.Replicas,
			NodeRole: group.NodeRole,
		},
		Template: Template{
			Version:                    group.Version,
			Cores:                      group.Cpu,
			Memory:                     group.Memory,
			Interfaces:                 interfaces,
			Gpus:                       group.Gpu,
			NetworkInterfaceMultiqueue: group.NetworkInterfaceMultiqueue,
			BootDisk: BootDisk{
				Storage:          storage.String(),
				StorageClassName: group.StorageClass,
			},
		},
	}
	return nil
}

// validateNodeRole checks a node role is valid as both the node-role label name and value. Empty is valid.
func validateNodeRole(role string) error {
	if role == "" {
		return nil
	}
	errs := k8svalidation.IsQualifiedName(nodeRoleLabelPrefix + role)
	errs = append(errs, k8svalidation.IsValidLabelValue(role)...)
	if len(errs) > 0 {
		return &NodeRoleError{Role: role, Reasons: errs}
	}
	return nil
}

// NodeRoleError is a node role rejected by validateNodeRole.
type NodeRoleError struct {
	Role    string
	Reasons []string
}

func (e *NodeRoleError) Error() string {
	return fmt.Sprintf("invalid node role %q: %s", e.Role, strings.Join(e.Reasons, ", "))
}

// validateNodeGroupName checks a node group name, also used as the pool name and the default node role.
func validateNodeGroupName(name string) error {
	if len(name) > maxNodeGroupNameLength {
		return &NodeGroupNameError{Name: name, Reason: fmt.Sprintf("must be at most %d characters", maxNodeGroupNameLength)}
	}
	if !nodeGroupNameRegex.MatchString(name) {
		return &NodeGroupNameError{
			Name:   name,
			Reason: "must contain only letters, digits and '-', and start and end with a letter or digit",
		}
	}
	return nil
}

// NodeGroupNameError is a node group name rejected by the API.
type NodeGroupNameError struct {
	Name   string
	Reason string
}

func (e *NodeGroupNameError) Error() string {
	return fmt.Sprintf("invalid node group name %q: %s", e.Name, e.Reason)
}

// isSameGroup compares two Groups ignoring Replicas, Version and NodeRole.
func isSameGroup(g1, g2 Group) bool {
	if g1.Cpu != g2.Cpu ||
		g1.Memory != g2.Memory ||
		g1.BootDiskSize != g2.BootDiskSize ||
		g1.StorageClass != g2.StorageClass ||
		g1.Name != g2.Name ||
		!slices.Equal(g1.Gpu, g2.Gpu) ||
		g1.NetworkInterfaceMultiqueue != g2.NetworkInterfaceMultiqueue ||
		len(g1.Subnets) != len(g2.Subnets) {
		return false
	}

	for i := range g1.Subnets {
		if !isSameGroupSubnet(g1.Subnets[i], g2.Subnets[i]) {
			return false
		}
	}

	return true
}

// isSameGroupSubnet checks if two GroupSubnet objects have the same ID and Order.
// The new IDs are already normalized, so the comparison is exact: a stored ID in
// another form renders a different network name, and the version must change.
func isSameGroupSubnet(s1, s2 GroupSubnet) bool {
	return s1.Id == s2.Id && s1.Order == s2.Order
}

// kubeVersionAtLeast checks if version is >= minMajor.minMinor.
func kubeVersionAtLeast(version string, minMajor, minMinor int) bool {
	v := version
	if len(v) > 0 && (v[0] == 'v' || v[0] == 'V') {
		v = v[1:]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return false
	}
	return major > minMajor || (major == minMajor && minor >= minMinor)
}
