package project

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"

	operatorv1alpha1 "github.com/super-phenix/superphenix/api/operator/v1alpha1"
)

// The platform is what Superphenix provides to the GitOps resources of the projects: the
// availability zones they deploy to, and the charts and enforced values of the products deployed
// there. It is configured in a ConfigMap of the operator namespace, templated by the operator
// chart, independently of the configuration of the console.

// PlatformConfigMapKey is the key of the platform ConfigMap holding the platform configuration.
const PlatformConfigMapKey = "platform.yaml"

var (
	// errPlatformNotConfigured means that no platform ConfigMap is configured, or that it does not exist.
	errPlatformNotConfigured = errors.New("the GitOps platform is not configured")
	// errPlatformInvalid means that the platform configuration cannot be used.
	errPlatformInvalid = errors.New("invalid GitOps platform configuration")
)

// platformConfig is the content of the platform ConfigMap.
type platformConfig struct {
	// AvailabilityZones are the zones the GitOps resources can deploy to, each matching a Cluster.
	AvailabilityZones []zoneConfig `json:"availabilityZones"`
	// Products are the charts and enforced values of the products, by sfs-gitops product key.
	Products map[string]productConfig `json:"products"`
}

// zoneConfig is an availability zone of the platform.
type zoneConfig struct {
	// FullName is the name of the Cluster CR of the zone.
	FullName string `json:"fullName"`
	// ShortName names the zone in the values repository (the location of the resources), and in
	// the names of the Applications deployed per zone.
	ShortName string `json:"shortName"`
	// Private restricts the zone to the organizations of OrganizationWhitelist.
	Private               bool     `json:"private"`
	OrganizationWhitelist []string `json:"organizationWhitelist"`
	// Values are the other fields of the zone: platform values of every product deployed in it.
	Values map[string]any `json:"-"`
}

// zoneFields are the fields of a zone that are not platform values.
var zoneFields = []string{"fullName", "shortName", "private", "organizationWhitelist"}

// UnmarshalJSON reads the fields of the zone, and keeps the other ones as its values.
func (z *zoneConfig) UnmarshalJSON(data []byte) error {
	type fields zoneConfig // without this method
	if err := json.Unmarshal(data, (*fields)(z)); err != nil {
		return err
	}
	if err := json.Unmarshal(data, &z.Values); err != nil {
		return err
	}
	for _, field := range zoneFields {
		delete(z.Values, field)
	}
	if len(z.Values) == 0 {
		z.Values = nil
	}
	return nil
}

// allows reports whether the organization can deploy to the zone.
func (z zoneConfig) allows(organizationID string) bool {
	return !z.Private || slices.Contains(z.OrganizationWhitelist, organizationID)
}

// productConfig is a product of the platform: its chart, the versions of its resources, and the
// values it enforces. SPXVersions replaces the chart and the versions according to the
// Superphenix version of the cluster of the zone.
type productConfig struct {
	Chart    *chartConfig    `json:"chart,omitempty"`
	Versions []versionConfig `json:"versions,omitempty"`
	// SPXVersions are keyed by the minimum Superphenix version they apply to: a zone uses the
	// profile of the highest key lower than or equal to the version of its cluster. When set,
	// the product is not offered in the zones no profile applies to.
	SPXVersions map[string]productProfile `json:"spxVersions,omitempty"`
	// Values are enforced on every resource of the product.
	Values map[string]any `json:"values,omitempty"`
	// ProtectedKeys are top-level values of the product chart that only the platform sets: they
	// are removed from the values repository.
	ProtectedKeys []string `json:"protectedKeys,omitempty"`
}

// productProfile is the chart and the versions of a product for some Superphenix versions.
type productProfile struct {
	Chart    *chartConfig    `json:"chart,omitempty"`
	Versions []versionConfig `json:"versions,omitempty"`
}

// versionConfig is a version of the resources of a product, with its own chart when it differs.
type versionConfig struct {
	Version string       `json:"version"`
	Chart   *chartConfig `json:"chart,omitempty"`
}

// versionOffer is a version offered in a zone, as sfs-gitops reads it: keyed by version.
type versionOffer struct {
	Chart *chartConfig `json:"chart,omitempty"`
}

// chartConfig is a chart, in a Helm or OCI repository (Chart) or in a Git repository (Path).
type chartConfig struct {
	RepoURL        string `json:"repoURL"`
	Chart          string `json:"chart,omitempty"`
	Path           string `json:"path,omitempty"`
	TargetRevision string `json:"targetRevision"`
}

// platformZone is an availability zone of a project, as sfs-gitops reads it.
type platformZone struct {
	Name        string                     `json:"name"`
	Destination string                     `json:"destination"`
	Values      map[string]any             `json:"values,omitempty"`
	Products    map[string]platformProduct `json:"products"`
}

// platformProduct is a product offered in a zone, as sfs-gitops reads it.
type platformProduct struct {
	Chart         *chartConfig            `json:"chart"`
	Versions      map[string]versionOffer `json:"versions,omitempty"`
	Values        map[string]any          `json:"values,omitempty"`
	ProtectedKeys []string                `json:"protectedKeys,omitempty"`
}

// zoneTarget is a cluster an availability zone of a project deploys to.
type zoneTarget struct {
	// Cluster is the name of the Cluster CR.
	Cluster string
	// Destination is its Argo CD destination.
	Destination string
	// Version is its Superphenix version, empty while unknown.
	Version string
}

// parsePlatformConfig reads and validates a platform configuration.
func parsePlatformConfig(data string) (*platformConfig, error) {
	config := &platformConfig{}
	if err := yaml.Unmarshal([]byte(data), config); err != nil {
		return nil, fmt.Errorf("%w: %w", errPlatformInvalid, err)
	}
	if errs := config.validate(); len(errs) > 0 {
		return nil, fmt.Errorf("%w: %s", errPlatformInvalid, strings.Join(errs, "; "))
	}
	return config, nil
}

// validate returns the errors of the configuration.
func (c *platformConfig) validate() []string {
	var errs []string
	fullNames, shortNames := map[string]bool{}, map[string]bool{}
	for i, zone := range c.AvailabilityZones {
		path := fmt.Sprintf("availabilityZones[%d]", i)
		switch {
		case zone.FullName == "":
			errs = append(errs, path+".fullName must be set")
		case fullNames[zone.FullName]:
			errs = append(errs, fmt.Sprintf("%s.fullName: %q is used by another zone", path, zone.FullName))
		}
		switch {
		case zone.ShortName == "":
			errs = append(errs, path+".shortName must be set")
		case shortNames[zone.ShortName]:
			errs = append(errs, fmt.Sprintf("%s.shortName: %q is used by another zone", path, zone.ShortName))
		default:
			for _, msg := range validation.IsDNS1123Label(zone.ShortName) {
				errs = append(errs, fmt.Sprintf("%s.shortName %q: %s", path, zone.ShortName, msg))
			}
		}
		fullNames[zone.FullName], shortNames[zone.ShortName] = true, true
	}

	for _, key := range slices.Sorted(maps.Keys(c.Products)) {
		product, path := c.Products[key], "products."+key
		if product.Chart == nil && len(product.SPXVersions) == 0 {
			errs = append(errs, path+" must set chart or spxVersions")
		}
		errs = append(errs, validateCharts(path, product.Chart, product.Versions)...)
		seen := map[string]string{}
		for _, spxVersion := range slices.Sorted(maps.Keys(product.SPXVersions)) {
			profile, profilePath := product.SPXVersions[spxVersion], fmt.Sprintf("%s.spxVersions[%q]", path, spxVersion)
			if v, err := parseSPXVersion(spxVersion); err != nil {
				errs = append(errs, fmt.Sprintf("%s: key must be a semantic version: %s", profilePath, err))
			} else if other, ok := seen[v.String()]; ok {
				errs = append(errs, fmt.Sprintf("%s: same version as %q", profilePath, other))
			} else {
				seen[v.String()] = spxVersion
			}
			if profile.Chart == nil && product.Chart == nil {
				errs = append(errs, profilePath+".chart must be set, the product has no chart")
			}
			errs = append(errs, validateCharts(profilePath, profile.Chart, profile.Versions)...)
		}
	}
	return errs
}

// validateCharts returns the errors of a chart and of versions.
func validateCharts(path string, chart *chartConfig, versions []versionConfig) []string {
	errs := validateChart(path+".chart", chart)
	seen := map[string]bool{}
	for i, version := range versions {
		versionPath := fmt.Sprintf("%s.versions[%d]", path, i)
		switch {
		case version.Version == "":
			errs = append(errs, versionPath+".version must be set")
		case seen[version.Version]:
			errs = append(errs, fmt.Sprintf("%s: version %q is listed twice", versionPath, version.Version))
		}
		seen[version.Version] = true
		errs = append(errs, validateChart(versionPath+".chart", version.Chart)...)
	}
	return errs
}

func validateChart(path string, chart *chartConfig) []string {
	switch {
	case chart == nil:
		return nil
	case chart.RepoURL == "" || chart.TargetRevision == "":
		return []string{path + " must set repoURL and targetRevision"}
	case (chart.Chart == "") == (chart.Path == ""):
		return []string{path + " must set either chart or path"}
	}
	return nil
}

// parseSPXVersion parses a Superphenix version, ignoring its pre-release and metadata.
func parseSPXVersion(raw string) (*semver.Version, error) {
	v, err := semver.NewVersion(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	return semver.New(v.Major(), v.Minor(), v.Patch(), "", ""), nil
}

// offer returns the product as offered in a zone whose cluster runs spxVersion, and whether it
// is offered there.
func (p productConfig) offer(spxVersion string) (platformProduct, bool) {
	chart, versions := p.Chart, p.Versions
	if len(p.SPXVersions) > 0 {
		profile, ok := p.profile(spxVersion)
		if !ok {
			return platformProduct{}, false
		}
		chart = cmp.Or(profile.Chart, chart)
		if profile.Versions != nil {
			versions = profile.Versions
		}
	}
	if chart == nil {
		return platformProduct{}, false
	}
	var offered map[string]versionOffer
	if len(versions) > 0 {
		offered = make(map[string]versionOffer, len(versions))
		for _, version := range versions {
			offered[version.Version] = versionOffer{Chart: version.Chart}
		}
	}
	return platformProduct{Chart: chart, Versions: offered, Values: p.Values, ProtectedKeys: p.ProtectedKeys}, true
}

// profile returns the profile of the highest key lower than or equal to spxVersion.
func (p productConfig) profile(spxVersion string) (productProfile, bool) {
	version, err := parseSPXVersion(spxVersion)
	if err != nil {
		return productProfile{}, false
	}
	var best *semver.Version
	var profile productProfile
	for key, candidate := range p.SPXVersions {
		minVersion, err := parseSPXVersion(key)
		if err != nil || minVersion.GreaterThan(version) {
			continue
		}
		if best == nil || minVersion.GreaterThan(best) {
			best, profile = minVersion, candidate
		}
	}
	return profile, best != nil
}

// zones returns the availability zones of the platform the organization can deploy to with the
// clusters of a project, and the clusters it cannot deploy to, with the reason.
func (c *platformConfig) zones(organizationID string, targets []zoneTarget) ([]platformZone, []string) {
	zones := []platformZone{}
	var unavailable []string
	for _, target := range targets {
		i := slices.IndexFunc(c.AvailabilityZones, func(zone zoneConfig) bool { return zone.FullName == target.Cluster })
		if i < 0 {
			unavailable = append(unavailable, target.Cluster+" (not in the platform configuration)")
			continue
		}
		config := c.AvailabilityZones[i]
		if !config.allows(organizationID) {
			unavailable = append(unavailable, target.Cluster+" (private, the organization is not whitelisted)")
			continue
		}
		zone := platformZone{
			Name:        config.ShortName,
			Destination: target.Destination,
			Values:      config.Values,
			Products:    map[string]platformProduct{},
		}
		for key, product := range c.Products {
			if offer, ok := product.offer(target.Version); ok {
				zone.Products[key] = offer
			}
		}
		zones = append(zones, zone)
	}
	return zones, unavailable
}

// platformConfig reads the platform configuration from its ConfigMap.
func (r *Reconciler) platformConfig(ctx context.Context) (*platformConfig, error) {
	if r.PlatformConfigMap == "" {
		return nil, fmt.Errorf("%w: no platform ConfigMap is set", errPlatformNotConfigured)
	}
	key := types.NamespacedName{Name: r.PlatformConfigMap, Namespace: r.OperatorNamespace}
	configMap := &corev1.ConfigMap{}
	if err := r.Get(ctx, key, configMap); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("%w: ConfigMap %s not found", errPlatformNotConfigured, key)
		}
		return nil, err
	}
	config, err := parsePlatformConfig(configMap.Data[PlatformConfigMapKey])
	if err != nil {
		return nil, fmt.Errorf("ConfigMap %s, key %s: %w", key, PlatformConfigMapKey, err)
	}
	return config, nil
}

// isPlatformConfigMap reports whether obj is the platform ConfigMap.
func (r *Reconciler) isPlatformConfigMap(obj interface {
	GetName() string
	GetNamespace() string
}) bool {
	return r.PlatformConfigMap != "" && obj.GetName() == r.PlatformConfigMap && obj.GetNamespace() == r.OperatorNamespace
}

// platformReason returns the GitOpsReady reason of an error reading the platform configuration.
func platformReason(err error) string {
	if errors.Is(err, errPlatformInvalid) {
		return operatorv1alpha1.ReasonPlatformInvalid
	}
	return operatorv1alpha1.ReasonPlatformUnavailable
}
