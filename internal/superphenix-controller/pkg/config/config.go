package config

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
	k8sNet "k8s.io/utils/net"
)

const (
	AppName = "superphenix-controller" // Name of the application in lowercase, used to determine the configuration path
)

var (
	FileNotFound = errors.New("couldn't find configuration file")
)

// ContainerDiskCatalogEntry is one mountable container-disk type for this AZ.
// The ID is also used as the volume name on the VM spec.
type ContainerDiskCatalogEntry struct {
	ID          string   `yaml:"-" json:"id"`
	DisplayName string   `yaml:"displayName" json:"displayName"`
	Image       string   `yaml:"image" json:"image"`
	Bus         string   `yaml:"bus" json:"bus"` // "sata" | "virtio"
	SupportedOS []string `yaml:"supportedOS" json:"supportedOS"`
	Recommended bool     `yaml:"recommended" json:"recommended"`
}

// GpuClassEntry maps a user-facing GPU class (the map key) to the KubeVirt
// device name exposed by the hosts. DeviceName is internal and never returned.
type GpuClassEntry struct {
	ID          string `yaml:"-" json:"id"`
	DisplayName string `yaml:"displayName" json:"displayName"`
	DeviceName  string `yaml:"deviceName" json:"-"`
}

// KeyValue is one entry of a KeyValueList.
type KeyValue struct {
	Key   string `yaml:"key"`
	Value string `yaml:"value"`
}

// KeyValueList holds case-sensitive map entries (annotations, labels)
// as a list, since viper lowercases YAML map keys.
type KeyValueList []KeyValue

// Map returns the entries as a map.
func (l KeyValueList) Map() map[string]string {
	m := make(map[string]string, len(l))
	for _, e := range l {
		m[e.Key] = e.Value
	}
	return m
}

type Config struct {
	AzName  string `yaml:"azName"`
	Logging struct {
		Pretty bool
	}

	ContainerDiskCatalog map[string]ContainerDiskCatalogEntry `yaml:"containerDiskCatalog"`

	Http struct {
		Address    string `yaml:"address"`
		AuthSecret string `yaml:"authSecret"`
	} `yaml:"http"`

	Webhook struct {
		Enabled  bool   `yaml:"enabled"`
		Address  string `yaml:"address"`
		CertFile string `yaml:"certFile"`
		KeyFile  string `yaml:"keyFile"`
	} `yaml:"webhook"`

	Tracing struct {
		Enabled        bool
		Address        string
		CleanupTimeout time.Duration
		BatchTimeout   time.Duration
	}

	Metrics struct {
		Enabled  bool
		Endpoint string
		Address  string
		Port     int
	}

	Swagger struct {
		BaseURL string `yaml:"baseUrl"`
	} `yaml:"swagger"`

	SpxPrefix string `yaml:"spxPrefix"`

	ProductsConfig struct {
		NatGatewayDefault struct {
			ExternalSubnets []string `yaml:"externalSubnets"`
			DefaultRoutes   []struct {
				Cidr      string `yaml:"cidr"`
				NextHopIP string `yaml:"nextHopIP"`
			} `yaml:"defaultRoutes"`
			BgpSpeaker struct {
				Enabled               bool          `yaml:"enabled"`
				ASN                   uint32        `yaml:"asn"`
				RemoteASN             uint32        `yaml:"remoteAsn"`
				Neighbors             []string      `yaml:"neighbors"`
				HoldTime              time.Duration `yaml:"holdTime"`
				RouterID              string        `yaml:"routerId"`
				Password              string        `yaml:"password"`
				EnableGracefulRestart bool          `yaml:"enableGracefulRestart"`
				ExtraArgs             []string      `yaml:"extraArgs"`
			} `yaml:"bgpSpeaker"`
		} `yaml:"natGatewayDefault"`
		EipDefault struct {
			ExternalSubnet string `yaml:"externalSubnet"`
		} `yaml:"eipDefault"`

		Datavolume struct {
			DefaultAnnotations KeyValueList `yaml:"defaultAnnotations"`
		} `yaml:"datavolume"`

		BlockStorage struct {
			StorageClassMapping map[string]string `yaml:"storageClassMapping"`
		} `yaml:"blockStorage"`

		Compute struct {
			DeviceMapping map[string]GpuClassEntry `yaml:"deviceMapping"`
		} `yaml:"compute"`

		ObjectStorage struct {
			StorageClassMapping map[string]string `yaml:"storageClassMapping"`
			MaxBucketSize       string            `yaml:"maxBucketSize"`
			MaxBucketObjects    uint64            `yaml:"maxBucketObjects"`
		} `yaml:"objectStorage"`

		Subnets struct {
			Mtu              int  `yaml:"mtu"`
			MtuAutodetection bool `yaml:"mtuAutodetection"`
			// AllowedCidrs lists the ranges customer subnets must fit in.
			AllowedCidrs []string `yaml:"allowedCidrs"`
			// AllowedNetworks is AllowedCidrs parsed at load time.
			AllowedNetworks []*net.IPNet `yaml:"-" mapstructure:"-"`
			// ReservedCidrs lists the ranges customer subnets must not overlap.
			ReservedCidrs []string `yaml:"reservedCidrs"`
			// ReservedNetworks is ReservedCidrs parsed at load time.
			ReservedNetworks []*net.IPNet `yaml:"-" mapstructure:"-"`
		} `yaml:"subnets"`
	} `yaml:"productsConfig"`

	DisableEditionForResourcesByLabels KeyValueList `yaml:"disableEditionForResourcesByLabels"`

	GarbageCollection struct {
		Interval     time.Duration `yaml:"interval"`
		Timeout      time.Duration `yaml:"timeout"`
		LabelMarkKey string        `yaml:"labelMarkKey"`
		Delay        time.Duration `yaml:"delay"`
		Debug        bool          `yaml:"debug"`
	} `yaml:"garbage_collection"`

	KubernetesConfig struct {
		QPS   float32 `yaml:"qps"`
		Burst int     `yaml:"burst"`
	} `yaml:"kubernetesConfig"`
}

var defaultConfig = []byte(`
azName: ""
logging:
  pretty: true
http:
  address: ":8080"
  authSecret: "secret"
webhook:
  enabled: false
  address: ":8443"
  certFile: ""
  keyFile: ""
tracing:
  enabled: false
  address: "http://94.23.250.59:14268/api/traces"
  cleanupTimeout: "5s"
  batchTimeout: "10s"
metrics:
  enabled: false
  endpoint: "/metrics"
  address: ""
  port: 9090
swagger:
  baseURL: "localhost:8080"
spxPrefix: "spx"
containerDiskCatalog: {}
productsConfig:
  natGatewayDefault:
    externalSubnets:
      - spx-internal-bgp
    defaultRoutes:
      - cidr: 198.18.0.0/16
        nextHopIP: gateway
    bgpSpeaker:
      enabled: false
      asn: 65500
      remoteAsn: 65000
      neighbors:
        - "172.17.0.1"
        - "fd00:0:0:ffff::1"
      extraArgs:
        - -v5
        - --graceful-restart
  eipDefault:
    externalSubnet: external-subnet
  datavolume:
    defaultAnnotations:
      - key: "v1.multus-cni.io/default-network"
        value: "kube-system/system-isolated-egress"
      - key: "cdi.kubevirt.io/allowClaimAdoption"
        value: "true"
  blockStorage:
    storageClassMapping: {}
  compute:
    deviceMapping: {}
  objectStorage:
    storageClassMapping: {}
    maxBucketSize: "1Ti"
    maxBucketObjects: 1000000
  subnets:
    mtu: 1500
    mtuAutodetection: true
    allowedCidrs:
      - 10.0.0.0/8
      - 172.16.0.0/12
      - 192.168.0.0/16
      - 224.0.0.0/4
      - 240.0.0.0/4
      - fc00::/7
      - 64:ff9b:1::/48
    reservedCidrs:
      - 198.18.0.0/16
      - fd00:169:254::/48
      - fd00:100::/96
      - fc00:100::/96
disableEditionForResourcesByLabels:
  - key: "app.kubernetes.io/name"
    value: "sfs-kaas"
  - key: "app.kubernetes.io/name"
    value: "sfs-dbaas-postgresql"
garbageCollection:
  interval: 15m
  timeout: 10m
  labelMarkKey: "superphenix.net/markedForDeletion"
  delay: 48h
  debug: true
kubernetesConfig:
  qps: 100
  burst: 100
`)

// Global is the global configuration of this application, provisioned once LoadConfig is called
var Global Config

// v is a viper instance with a custom key delimiter to avoid treating dots
// in YAML map keys (e.g. "cdi.kubevirt.io/allowClaimAdoption") as nested paths.
var v = viper.NewWithOptions(viper.KeyDelimiter("::"))

// LoadConfig loads the configuration from the file-system, environment variables and flags.
// The retrieved configuration is merged with the defaults values defined in this package,
// with user defined values taking priority over the hardcoded default values.
func LoadConfig() error {
	// Fetch configs from config.yaml
	v.SetConfigName("config")
	v.SetConfigType("yaml")

	// Places where the config file can be stored
	v.AddConfigPath("/etc/" + AppName + "/")
	v.AddConfigPath(".")

	// Enable overriding values using env variables
	v.SetEnvPrefix(strings.ToUpper(AppName))
	v.SetEnvKeyReplacer(strings.NewReplacer("::", "_"))
	v.AutomaticEnv()

	// Set the default configuration
	if err := LoadDefaults(); err != nil {
		return fmt.Errorf("failed to load default configuration: %s", err.Error())
	}

	// Find and read the config file supplied by the user
	err := v.ReadInConfig()
	if err != nil && errors.Is(err, err.(viper.ConfigFileNotFoundError)) {
		return FileNotFound
	}

	if err != nil {
		return fmt.Errorf("failed to read configuration file: %s", err.Error())
	}

	if err := v.Unmarshal(&Global); err != nil {
		return err
	}
	populateCatalogIDs()
	return parseSubnetCidrs()
}

// LoadDefaults loads the default application configuration into Global
func LoadDefaults() error {
	v.SetConfigType("yaml")
	err := v.ReadConfig(bytes.NewBuffer(defaultConfig))
	if err != nil {
		return err
	}

	if err := v.Unmarshal(&Global); err != nil {
		return err
	}
	populateCatalogIDs()
	return parseSubnetCidrs()
}

// populateCatalogIDs sets each ContainerDiskCatalogEntry.ID and GpuClassEntry.ID
// from its map key. GPU classes without a device name are dropped, and an empty
// display name falls back to the ID.
func populateCatalogIDs() {
	for id, entry := range Global.ContainerDiskCatalog {
		entry.ID = id
		Global.ContainerDiskCatalog[id] = entry
	}
	for id, entry := range Global.ProductsConfig.Compute.DeviceMapping {
		if entry.DeviceName == "" {
			log.Warn().Str("gpuClass", id).Msg("Ignoring GPU class without deviceName")
			delete(Global.ProductsConfig.Compute.DeviceMapping, id)
			continue
		}
		entry.ID = id
		if entry.DisplayName == "" {
			entry.DisplayName = id
		}
		Global.ProductsConfig.Compute.DeviceMapping[id] = entry
	}
}

// parseSubnetCidrs parses the subnet allowed and reserved CIDRs into
// AllowedNetworks and ReservedNetworks. An empty allowed list is rejected,
// as it would forbid every subnet; the reserved list may be empty.
func parseSubnetCidrs() error {
	subnets := &Global.ProductsConfig.Subnets
	if len(subnets.AllowedCidrs) == 0 {
		return errors.New("productsConfig.subnets.allowedCidrs must not be empty")
	}
	allowed, err := k8sNet.ParseCIDRs(subnets.AllowedCidrs)
	if err != nil {
		return fmt.Errorf("invalid productsConfig.subnets.allowedCidrs: %w", err)
	}
	reserved, err := k8sNet.ParseCIDRs(subnets.ReservedCidrs)
	if err != nil {
		return fmt.Errorf("invalid productsConfig.subnets.reservedCidrs: %w", err)
	}
	subnets.AllowedNetworks = allowed
	subnets.ReservedNetworks = reserved
	return nil
}
