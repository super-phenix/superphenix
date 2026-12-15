# superphenix-operator

![Version: 0.0.0](https://img.shields.io/badge/Version-0.0.0-informational?style=flat-square)  ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square)

## Introduction

The Superphenix Operator is the core component responsible for managing the lifecycle of Superphenix clusters.

- **Management Cluster Deployment**: This operator is installed on the management cluster of SPX.
- **Cluster Lifecycle Management**: It handles the installation and lifecycle management of Superphenix clusters using the `Cluster` Custom Resource Definition (CRD).
- **Deployment Engine**: It deploys an ArgoCD instance as the deployment engine used to bootstrap all Superphenix clusters.
- **Self-Management**: The management configuration (API, Console, etc.) is handled via the Helm chart, which deploys a `Cluster` resource pointing to the local Kubernetes cluster where the operator is running.
- **Versatility**: The operator can be used to install various types of clusters, including hyperconverged or decoupled Availability Zones (AZs), storage clusters, and workload clusters.

## Values

<table>
	<thead>
		<th>Key</th>
		<th>Type</th>
		<th>Default</th>
		<th>Description</th>
	</thead>
	<tbody>
		<tr>
			<td>affinity</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Affinity rules for pod assignment.</td>
		</tr>
		<tr>
			<td>clusters</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Superphenix clusters to be managed by this operator. You can either create the Cluster CRs by hand or use this field to define your clusters from the chart.</td>
		</tr>
		<tr>
			<td>config</td>
			<td>object</td>
			<td><pre lang="json">
{
  "allowInsecureClusterConnections": false,
  "api": {
    "adminSecret": {
      "key": "admin-secret",
      "name": "superphenix-api-admin"
    },
    "adminURL": "",
    "resyncPeriod": "10m"
  },
  "argocd": {
    "chart": {
      "url": "",
      "version": ""
    },
    "ha": {
      "enabled": false
    },
    "values": {}
  },
  "database": {
    "autoConnect": false,
    "host": "",
    "name": "",
    "password": "",
    "port": "",
    "user": ""
  },
  "disableVersionValidation": false,
  "enableHTTP2": false,
  "gitops": {
    "chart": "",
    "path": "",
    "platform": {
      "availabilityZones": [],
      "products": {
        "backups": {
          "chart": {
            "chart": "sfs-baas",
            "repoURL": "ghcr.io/super-phenix/charts",
            "targetRevision": "0.2.1"
          }
        },
        "iaas": {
          "chart": {
            "chart": "sfs-iaas",
            "repoURL": "ghcr.io/super-phenix/charts",
            "targetRevision": "1.4.2"
          },
          "protectedKeys": [
            "bgpSpeaker",
            "mtu",
            "mtuAutodetection",
            "quota",
            "global"
          ]
        },
        "kubernetes": {
          "protectedKeys": [
            "azDomains",
            "azCount",
            "defaultImageUrl",
            "clusterDefaults",
            "dataStoreDefaults",
            "kubevirtCsi"
          ],
          "spxVersions": {
            "0.0.0": {
              "chart": {
                "chart": "sfs-kaas",
                "repoURL": "ghcr.io/super-phenix/charts",
                "targetRevision": "0.6.3"
              },
              "versions": [
                {
                  "version": "v1.36.3"
                },
                {
                  "version": "v1.35.5"
                }
              ]
            },
            "0.10.0": {
              "chart": {
                "chart": "sfs-kaas",
                "repoURL": "ghcr.io/super-phenix/charts",
                "targetRevision": "0.10.0"
              },
              "versions": [
                {
                  "version": "v1.36.3"
                },
                {
                  "version": "v1.35.5"
                }
              ]
            },
            "0.11.0": {
              "chart": {
                "chart": "sfs-kaas",
                "repoURL": "ghcr.io/super-phenix/charts",
                "targetRevision": "0.11.0"
              },
              "versions": [
                {
                  "version": "v1.37.2"
                },
                {
                  "version": "v1.36.3"
                },
                {
                  "version": "v1.35.5"
                }
              ]
            }
          }
        }
      }
    },
    "platformConfigMap": "superphenix-gitops-platform",
    "repoURL": "",
    "targetRevision": ""
  },
  "redfishInsecureSkipVerify": false,
  "syncPeriod": "5m",
  "syncTimeout": "15m",
  "system": {
    "chartName": "superphenix-system",
    "repoURL": "ghcr.io/super-phenix/charts",
    "version": ""
  },
  "talosManager": {
    "chart": {
      "url": "ghcr.io/super-phenix/charts",
      "version": "0.1.0"
    }
  },
  "telemetry": {
    "disabled": false
  },
  "valuesConfigMap": {
    "name": "superphenix-mgmt-values"
  }
}
</pre>
</td>
			<td>Superphenix operator configuration</td>
		</tr>
		<tr>
			<td>config.allowInsecureClusterConnections</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Allow cluster connection Secrets to set `insecure: "true"`, which disables TLS verification of the remote cluster API server (`--allow-insecure-cluster-connections`). When false, such Secrets are rejected and the cluster is reported with an InvalidSecret condition: provide `caData` instead. Not recommended.</td>
		</tr>
		<tr>
			<td>config.api</td>
			<td>object</td>
			<td><pre lang="json">
{
  "adminSecret": {
    "key": "admin-secret",
    "name": "superphenix-api-admin"
  },
  "adminURL": "",
  "resyncPeriod": "10m"
}
</pre>
</td>
			<td>Superphenix API, against which the operator binds the Organization and Project resources to existing organizations and projects. The operator deploys the API: it starts without it, and binds the resources once the API answers.</td>
		</tr>
		<tr>
			<td>config.api.adminSecret.key</td>
			<td>string</td>
			<td><pre lang="json">
"admin-secret"
</pre>
</td>
			<td>Key of the admin secret in the Secret.</td>
		</tr>
		<tr>
			<td>config.api.adminSecret.name</td>
			<td>string</td>
			<td><pre lang="json">
"superphenix-api-admin"
</pre>
</td>
			<td>Secret, in the operator namespace, holding the API admin secret. The superphenix-api chart generates it.</td>
		</tr>
		<tr>
			<td>config.api.adminURL</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Root URL of the API admin server. Defaults to http://superphenix-api.<operator namespace>.svc:7000.</td>
		</tr>
		<tr>
			<td>config.api.resyncPeriod</td>
			<td>string</td>
			<td><pre lang="json">
"10m"
</pre>
</td>
			<td>How often bound Organizations and Projects are checked again, to report those deleted through the API.</td>
		</tr>
		<tr>
			<td>config.argocd.chart</td>
			<td>object</td>
			<td><pre lang="json">
{
  "url": "",
  "version": ""
}
</pre>
</td>
			<td>Override the ArgoCD chart location and version.</td>
		</tr>
		<tr>
			<td>config.argocd.ha</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": false
}
</pre>
</td>
			<td>ArgoCD configuration.</td>
		</tr>
		<tr>
			<td>config.argocd.ha.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Enable HA mode for ArgoCD deployment.</td>
		</tr>
		<tr>
			<td>config.argocd.values</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Arbitrary Helm values merged under the "argocd" ConfigMap key.</td>
		</tr>
		<tr>
			<td>config.database</td>
			<td>object</td>
			<td><pre lang="json">
{
  "autoConnect": false,
  "host": "",
  "name": "",
  "password": "",
  "port": "",
  "user": ""
}
</pre>
</td>
			<td>Superphenix Database, used by the toolbox only (see `toolbox.injectDatabaseCredentials`).</td>
		</tr>
		<tr>
			<td>config.database.autoConnect</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Use the default deployed PostgreSQL, through the 'postgres' secret.</td>
		</tr>
		<tr>
			<td>config.database.host</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>The host of the Superphenix Database.</td>
		</tr>
		<tr>
			<td>config.database.name</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>The name of the Superphenix Database.</td>
		</tr>
		<tr>
			<td>config.database.password</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>The password of the Superphenix Database.</td>
		</tr>
		<tr>
			<td>config.database.port</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>The port of the Superphenix Database.</td>
		</tr>
		<tr>
			<td>config.database.user</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>The user of the Superphenix Database.</td>
		</tr>
		<tr>
			<td>config.disableVersionValidation</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Disable validation of versions entirely.</td>
		</tr>
		<tr>
			<td>config.enableHTTP2</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Enable HTTP/2 for the metrics and webhook servers.</td>
		</tr>
		<tr>
			<td>config.gitops</td>
			<td>object</td>
			<td><pre lang="json">
{
  "chart": "",
  "path": "",
  "platform": {
    "availabilityZones": [],
    "products": {
      "backups": {
        "chart": {
          "chart": "sfs-baas",
          "repoURL": "ghcr.io/super-phenix/charts",
          "targetRevision": "0.2.1"
        }
      },
      "iaas": {
        "chart": {
          "chart": "sfs-iaas",
          "repoURL": "ghcr.io/super-phenix/charts",
          "targetRevision": "1.4.2"
        },
        "protectedKeys": [
          "bgpSpeaker",
          "mtu",
          "mtuAutodetection",
          "quota",
          "global"
        ]
      },
      "kubernetes": {
        "protectedKeys": [
          "azDomains",
          "azCount",
          "defaultImageUrl",
          "clusterDefaults",
          "dataStoreDefaults",
          "kubevirtCsi"
        ],
        "spxVersions": {
          "0.0.0": {
            "chart": {
              "chart": "sfs-kaas",
              "repoURL": "ghcr.io/super-phenix/charts",
              "targetRevision": "0.6.3"
            },
            "versions": [
              {
                "version": "v1.36.3"
              },
              {
                "version": "v1.35.5"
              }
            ]
          },
          "0.10.0": {
            "chart": {
              "chart": "sfs-kaas",
              "repoURL": "ghcr.io/super-phenix/charts",
              "targetRevision": "0.10.0"
            },
            "versions": [
              {
                "version": "v1.36.3"
              },
              {
                "version": "v1.35.5"
              }
            ]
          },
          "0.11.0": {
            "chart": {
              "chart": "sfs-kaas",
              "repoURL": "ghcr.io/super-phenix/charts",
              "targetRevision": "0.11.0"
            },
            "versions": [
              {
                "version": "v1.37.2"
              },
              {
                "version": "v1.36.3"
              },
              {
                "version": "v1.35.5"
              }
            ]
          }
        }
      }
    }
  },
  "platformConfigMap": "superphenix-gitops-platform",
  "repoURL": "",
  "targetRevision": ""
}
</pre>
</td>
			<td>Default chart of the GitOps Application of the Projects, which deploys the resources of their values repository. A Project can override it with spec.gitops.manifestLocation. Left empty, it is the sfs-gitops chart of ghcr.io/super-phenix/charts; another repository without `chart` nor `path` is a Git repository holding the chart at its root.</td>
		</tr>
		<tr>
			<td>config.gitops.chart</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Chart name, in a Helm or OCI repository. Defaults to sfs-gitops in the default repository.</td>
		</tr>
		<tr>
			<td>config.gitops.path</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Path of the chart, in a Git repository. Defaults to the root of the repository.</td>
		</tr>
		<tr>
			<td>config.gitops.platform.availabilityZones</td>
			<td>list</td>
			<td><pre lang="">
none
</pre>
</td>
			<td>Availability zones the GitOps resources can deploy to, one per Cluster. `fullName` is the name of the Cluster, `shortName` the `location` of the resources in the values repository and the name of the zone in the Application names. A `private` zone is only available to the organizations of `organizationWhitelist`. Every other field is a value of every product deployed in the zone, enforced over the values of the product.</td>
		</tr>
		<tr>
			<td>config.gitops.platform.products</td>
			<td>object</td>
			<td><pre lang="">
kubernetes, backups and iaas
</pre>
</td>
			<td>Products offered in every zone, keyed like the products of the sfs-gitops chart: - `chart`: the chart deploying the product (`repoURL`, `chart` or `path`, `targetRevision`). - `versions`: the versions of the resources users can deploy, each with its own `chart` if needed. - `spxVersions`: chart and versions by minimum Superphenix version of the cluster of the zone,   replacing `chart` and `versions`. The product is not offered where no key applies. - `values`: values enforced on every resource of the product, e.g. the `azDomains` of sfs-kaas   keyed by zone short name, or a default `deviceMapping`. - `protectedKeys`: top-level values of the chart the values repository cannot set.</td>
		</tr>
		<tr>
			<td>config.gitops.platformConfigMap</td>
			<td>string</td>
			<td><pre lang="json">
"superphenix-gitops-platform"
</pre>
</td>
			<td>What the platform provides to the GitOps resources of the Projects, rendered into the ConfigMap `platformConfigMap` read by the operator. It is independent of the configuration of the console (superphenix-api), so GitOps and the console can differ.</td>
		</tr>
		<tr>
			<td>config.gitops.repoURL</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Repository of the chart. Defaults to ghcr.io/super-phenix/charts.</td>
		</tr>
		<tr>
			<td>config.gitops.targetRevision</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Version of the chart, or Git revision. Defaults to the sfs-gitops version of the operator, or HEAD.</td>
		</tr>
		<tr>
			<td>config.redfishInsecureSkipVerify</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Skip TLS verification of the Redfish (BMC) endpoints contacted during PXE setup, in the Full Talos management mode (`--redfish-insecure-skip-verify`). BMCs often use self-signed certificates; prefer trusting them properly. Not recommended.</td>
		</tr>
		<tr>
			<td>config.syncPeriod</td>
			<td>string</td>
			<td><pre lang="json">
"5m"
</pre>
</td>
			<td>Interval at which to periodically resync sub-applications.</td>
		</tr>
		<tr>
			<td>config.syncTimeout</td>
			<td>string</td>
			<td><pre lang="json">
"15m"
</pre>
</td>
			<td>Duration after which an in-progress sub-application sync is considered stuck.</td>
		</tr>
		<tr>
			<td>config.system</td>
			<td>object</td>
			<td><pre lang="json">
{
  "chartName": "superphenix-system",
  "repoURL": "ghcr.io/super-phenix/charts",
  "version": ""
}
</pre>
</td>
			<td>Default system chart deployed by the cluster controller on every managed cluster. This can be overridden per cluster in the Cluster CR.</td>
		</tr>
		<tr>
			<td>config.system.chartName</td>
			<td>string</td>
			<td><pre lang="json">
"superphenix-system"
</pre>
</td>
			<td>Name of the system chart.</td>
		</tr>
		<tr>
			<td>config.system.repoURL</td>
			<td>string</td>
			<td><pre lang="json">
"ghcr.io/super-phenix/charts"
</pre>
</td>
			<td>Repository URL for the system chart.</td>
		</tr>
		<tr>
			<td>config.system.version</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Version of the system chart. If none provided, inherits from the operator chart.</td>
		</tr>
		<tr>
			<td>config.talosManager</td>
			<td>object</td>
			<td><pre lang="json">
{
  "chart": {
    "url": "ghcr.io/super-phenix/charts",
    "version": "0.1.0"
  }
}
</pre>
</td>
			<td>talos-manager chart deployed by the cluster controller for every managed cluster.</td>
		</tr>
		<tr>
			<td>config.talosManager.chart.url</td>
			<td>string</td>
			<td><pre lang="json">
"ghcr.io/super-phenix/charts"
</pre>
</td>
			<td>Repository URL for the talos-manager chart.</td>
		</tr>
		<tr>
			<td>config.talosManager.chart.version</td>
			<td>string</td>
			<td><pre lang="json">
"0.1.0"
</pre>
</td>
			<td>Version of the talos-manager chart.</td>
		</tr>
		<tr>
			<td>config.telemetry</td>
			<td>object</td>
			<td><pre lang="json">
{
  "disabled": false
}
</pre>
</td>
			<td>Telemetry settings.</td>
		</tr>
		<tr>
			<td>config.telemetry.disabled</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Disable sending anonymous telemetry.</td>
		</tr>
		<tr>
			<td>config.valuesConfigMap</td>
			<td>object</td>
			<td><pre lang="json">
{
  "name": "superphenix-mgmt-values"
}
</pre>
</td>
			<td>General ConfigMap holding Helm values overrides for all management components.</td>
		</tr>
		<tr>
			<td>health</td>
			<td>object</td>
			<td><pre lang="json">
{
  "probeBindAddress": ":8081"
}
</pre>
</td>
			<td>Health check configuration.</td>
		</tr>
		<tr>
			<td>health.probeBindAddress</td>
			<td>string</td>
			<td><pre lang="json">
":8081"
</pre>
</td>
			<td>The address the health probe endpoint binds to.</td>
		</tr>
		<tr>
			<td>image</td>
			<td>object</td>
			<td><pre lang="json">
{
  "pullPolicy": "IfNotPresent",
  "repository": "ghcr.io/super-phenix/superphenix-operator",
  "tag": ""
}
</pre>
</td>
			<td>Image configuration.</td>
		</tr>
		<tr>
			<td>image.pullPolicy</td>
			<td>string</td>
			<td><pre lang="json">
"IfNotPresent"
</pre>
</td>
			<td>Pull policy for the operator image.</td>
		</tr>
		<tr>
			<td>image.repository</td>
			<td>string</td>
			<td><pre lang="json">
"ghcr.io/super-phenix/superphenix-operator"
</pre>
</td>
			<td>Repository for the operator image.</td>
		</tr>
		<tr>
			<td>image.tag</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Overrides the image tag whose default is the chart appVersion.</td>
		</tr>
		<tr>
			<td>imagePullSecrets</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Secrets for pulling the operator image.</td>
		</tr>
		<tr>
			<td>installOnClusterWithoutCNI</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Install the operator on a Kubernetes cluster with no CNI configured.  This setting is required when bootstrapping a Superphenix cluster where the operator is responsible for installing the CNI (e.g. via the superphenix-system chart). Without a CNI, Kubernetes nodes are marked as 'NotReady' and pods cannot get an IP address from the pod network. Enabling this option: 1. Adds tolerations to the operator deployment so it can be scheduled on 'NotReady' nodes. 2. Configures the operator pod to use the host network (`hostNetwork: true`). 3. Configures the managed ArgoCD instance to use the host network (`hostNetwork: true`). 4. Sets the deployment strategy to 'Recreate' to avoid port conflicts during updates.  IMPORTANT: This should be set to false once the Superphenix cluster has been fully installed and a CNI is available and functional.</td>
		</tr>
		<tr>
			<td>leaderElection</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true
}
</pre>
</td>
			<td>Leader election configuration for HA deployment of the operator.</td>
		</tr>
		<tr>
			<td>leaderElection.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Enable leader election for the operator, necessary if running multiple replicas.</td>
		</tr>
		<tr>
			<td>management</td>
			<td>object</td>
			<td><pre lang="json">
{
  "availabilityZone": "",
  "lifecycle": {
    "cleanupOnDeletion": false,
    "manual": false,
    "pause": false
  },
  "region": "",
  "systemConfiguration": {},
  "systemLocation": {},
  "version": ""
}
</pre>
</td>
			<td>Superphenix management cluster configuration. This will create a Cluster resource for the management cluster, pointing to the Kubernetes cluster where the operator is installed. Only management configuration can be defined here. If you also want to install a Storage/Workload/Hyperconverged cluster on the Kubernetes cluster where the operator is installed, you need to create a separate Cluster CR manually or use the 'clusters' field below.</td>
		</tr>
		<tr>
			<td>management.availabilityZone</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Availability zone where the management cluster is located. This is optional, as the cluster will not be visible to end users. Defaults to "management".</td>
		</tr>
		<tr>
			<td>management.lifecycle</td>
			<td>object</td>
			<td><pre lang="json">
{
  "cleanupOnDeletion": false,
  "manual": false,
  "pause": false
}
</pre>
</td>
			<td>Lifecycle settings for the management cluster.</td>
		</tr>
		<tr>
			<td>management.lifecycle.cleanupOnDeletion</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Whether to clean up the cluster when it gets deleted.</td>
		</tr>
		<tr>
			<td>management.lifecycle.manual</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Whether to disable the autosync of all applications on the management cluster.</td>
		</tr>
		<tr>
			<td>management.lifecycle.pause</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Whether to pause the synchronization of the Superphenix stack on the management cluster.</td>
		</tr>
		<tr>
			<td>management.region</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Region where the management cluster is located. This is optional, as the cluster will not be visible to end users. Defaults to "management".</td>
		</tr>
		<tr>
			<td>management.systemConfiguration</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>System configuration for the management stack. This configuration is passed to the superphenix-system chart.</td>
		</tr>
		<tr>
			<td>management.systemLocation</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Override the default Superphenix system chart location. This is useful if you want to use a custom chart.</td>
		</tr>
		<tr>
			<td>management.version</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Override the default Superphenix system chart version. This is useful if you want to use a custom chart.</td>
		</tr>
		<tr>
			<td>metrics</td>
			<td>object</td>
			<td><pre lang="json">
{
  "bindAddress": "0",
  "prometheusRule": {
    "additionalLabels": {},
    "additionalRules": [],
    "annotations": {},
    "enabled": false,
    "rules": {
      "apiUnreachable": {
        "enabled": true,
        "for": "10m",
        "severity": "critical"
      },
      "argocdSyncLag": {
        "enabled": true,
        "for": "15m",
        "severity": "warning",
        "thresholdSeconds": 3600
      },
      "clusterNotReady": {
        "enabled": true,
        "for": "15m",
        "severity": "warning"
      },
      "clusterUnreachable": {
        "enabled": true,
        "for": "10m",
        "severity": "critical"
      },
      "reconcileErrors": {
        "enabled": true,
        "for": "30m",
        "severity": "warning"
      }
    },
    "selector": ""
  },
  "secure": true,
  "serviceMonitor": {
    "annotations": {},
    "bearerTokenSecret": {
      "key": "token",
      "name": ""
    },
    "enabled": false,
    "interval": "30s",
    "labels": {},
    "metricRelabelings": [],
    "relabelings": [],
    "scrapeTimeout": "10s",
    "tlsConfig": {
      "insecureSkipVerify": true
    }
  }
}
</pre>
</td>
			<td>Metrics configuration.</td>
		</tr>
		<tr>
			<td>metrics.bindAddress</td>
			<td>string</td>
			<td><pre lang="json">
"0"
</pre>
</td>
			<td>The address the metric endpoint binds to. Use "0" to disable. Use ":8443" for HTTPS or ":8080" for HTTP. When enabled, a metrics Service is created.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule</td>
			<td>object</td>
			<td><pre lang="json">
{
  "additionalLabels": {},
  "additionalRules": [],
  "annotations": {},
  "enabled": false,
  "rules": {
    "apiUnreachable": {
      "enabled": true,
      "for": "10m",
      "severity": "critical"
    },
    "argocdSyncLag": {
      "enabled": true,
      "for": "15m",
      "severity": "warning",
      "thresholdSeconds": 3600
    },
    "clusterNotReady": {
      "enabled": true,
      "for": "15m",
      "severity": "warning"
    },
    "clusterUnreachable": {
      "enabled": true,
      "for": "10m",
      "severity": "critical"
    },
    "reconcileErrors": {
      "enabled": true,
      "for": "30m",
      "severity": "warning"
    }
  },
  "selector": ""
}
</pre>
</td>
			<td>Prometheus Operator PrometheusRule with alerts on the operator metrics.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.additionalLabels</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Extra labels for the PrometheusRule (e.g. to match the Prometheus ruleSelector).</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.additionalRules</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Additional raw Prometheus rules appended to the group.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.annotations</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Annotations for the PrometheusRule.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Create a PrometheusRule (requires the monitoring.coreos.com CRDs).</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.rules</td>
			<td>object</td>
			<td><pre lang="json">
{
  "apiUnreachable": {
    "enabled": true,
    "for": "10m",
    "severity": "critical"
  },
  "argocdSyncLag": {
    "enabled": true,
    "for": "15m",
    "severity": "warning",
    "thresholdSeconds": 3600
  },
  "clusterNotReady": {
    "enabled": true,
    "for": "15m",
    "severity": "warning"
  },
  "clusterUnreachable": {
    "enabled": true,
    "for": "10m",
    "severity": "critical"
  },
  "reconcileErrors": {
    "enabled": true,
    "for": "30m",
    "severity": "warning"
  }
}
</pre>
</td>
			<td>Built-in alerts. Each can be disabled or tuned individually.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.rules.apiUnreachable</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true,
  "for": "10m",
  "severity": "critical"
}
</pre>
</td>
			<td>The operator cannot use the admin server of the Superphenix API (unreachable or wrong admin secret), so Organizations and Projects are not bound.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.rules.argocdSyncLag</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true,
  "for": "15m",
  "severity": "warning",
  "thresholdSeconds": 3600
}
</pre>
</td>
			<td>The root ArgoCD Application of a cluster has not finished a sync for more than thresholdSeconds.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.rules.clusterNotReady</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true,
  "for": "15m",
  "severity": "warning"
}
</pre>
</td>
			<td>A cluster has not been ready for a while.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.rules.clusterUnreachable</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true,
  "for": "10m",
  "severity": "critical"
}
</pre>
</td>
			<td>The operator cannot reach the API server of a cluster.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.rules.reconcileErrors</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true,
  "for": "30m",
  "severity": "warning"
}
</pre>
</td>
			<td>A controller keeps returning reconcile errors.</td>
		</tr>
		<tr>
			<td>metrics.prometheusRule.selector</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>PromQL label matchers scoping every alert to this operator. Defaults to `namespace="<release namespace>", job="superphenix-operator"` (the job set by the ServiceMonitor). Note: with the default honorLabels=false, the `namespace` label of the per-cluster metrics is renamed `exported_namespace` by Prometheus, and `namespace` holds the operator namespace.</td>
		</tr>
		<tr>
			<td>metrics.secure</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Whether to secure the metrics endpoint with TLS. The secure endpoint authenticates and authorizes callers with TokenReview/SubjectAccessReview: scrapers must present a ServiceAccount token bound to the `<fullname>-metrics-reader` ClusterRole (created by the chart). The certificate is self-signed.</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor</td>
			<td>object</td>
			<td><pre lang="json">
{
  "annotations": {},
  "bearerTokenSecret": {
    "key": "token",
    "name": ""
  },
  "enabled": false,
  "interval": "30s",
  "labels": {},
  "metricRelabelings": [],
  "relabelings": [],
  "scrapeTimeout": "10s",
  "tlsConfig": {
    "insecureSkipVerify": true
  }
}
</pre>
</td>
			<td>Prometheus Operator ServiceMonitor.</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.annotations</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Annotations for the ServiceMonitor.</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.bearerTokenSecret</td>
			<td>object</td>
			<td><pre lang="json">
{
  "key": "token",
  "name": ""
}
</pre>
</td>
			<td>Secret holding the bearer token used when metrics.secure is true. If name is empty, the Prometheus ServiceAccount token is used (bearerTokenFile). Either way, the identity must be bound to the `<fullname>-metrics-reader` ClusterRole.</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Create a ServiceMonitor (requires the monitoring.coreos.com CRDs).</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.interval</td>
			<td>string</td>
			<td><pre lang="json">
"30s"
</pre>
</td>
			<td>Scrape interval. Uses the Prometheus default if empty.</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.labels</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Extra labels for the ServiceMonitor (e.g. to match the Prometheus serviceMonitorSelector).</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.metricRelabelings</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Relabelings applied to the scraped samples.</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.relabelings</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Relabelings applied before scraping.</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.scrapeTimeout</td>
			<td>string</td>
			<td><pre lang="json">
"10s"
</pre>
</td>
			<td>Scrape timeout. Uses the Prometheus default if empty.</td>
		</tr>
		<tr>
			<td>metrics.serviceMonitor.tlsConfig</td>
			<td>object</td>
			<td><pre lang="json">
{
  "insecureSkipVerify": true
}
</pre>
</td>
			<td>TLS configuration used when metrics.secure is true. controller-runtime serves a self-signed certificate, hence insecureSkipVerify. Provide a CA and serverName if you configured a real certificate.</td>
		</tr>
		<tr>
			<td>namespace</td>
			<td>object</td>
			<td><pre lang="json">
{
  "annotations": {},
  "create": true,
  "labels": {},
  "podSecurity": {
    "enforce": "privileged"
  }
}
</pre>
</td>
			<td>Release namespace configuration.</td>
		</tr>
		<tr>
			<td>namespace.annotations</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Extra annotations for the Namespace.</td>
		</tr>
		<tr>
			<td>namespace.create</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Create the release Namespace from the chart. Kept true by default for backward compatibility. The Namespace carries the `helm.sh/resource-policy: keep` annotation, so Helm never deletes it (nor everything deployed inside it) on uninstall or when this is switched to false. IMPORTANT: when upgrading from a chart version that did not set this annotation, upgrade once with `create: true` first so the annotation lands on the live Namespace, then switch to false. Otherwise Helm deletes the Namespace and everything in it.</td>
		</tr>
		<tr>
			<td>namespace.labels</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Extra labels for the Namespace.</td>
		</tr>
		<tr>
			<td>namespace.podSecurity.enforce</td>
			<td>string</td>
			<td><pre lang="json">
"privileged"
</pre>
</td>
			<td>Pod Security Admission level enforced on the namespace (`pod-security.kubernetes.io/enforce`). Privileged is required because the operator (and the managed ArgoCD) use `hostNetwork` when installOnClusterWithoutCNI is enabled, and because the management stack deployed into this namespace contains workloads that do not fit the baseline/restricted profiles. Set to "" to not render the label.</td>
		</tr>
		<tr>
			<td>networkPolicy</td>
			<td>object</td>
			<td><pre lang="json">
{
  "egress": [],
  "enabled": false,
  "metrics": {
    "enabled": true,
    "namespaceSelector": {},
    "podSelector": {}
  }
}
</pre>
</td>
			<td>Network policy configuration.</td>
		</tr>
		<tr>
			<td>networkPolicy.egress</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Egress rules for the operator pods. Empty (the default) leaves egress unrestricted: the operator must reach DNS, the Kubernetes API server, chart registries (e.g. ghcr.io), the API servers of the managed clusters and their Redfish endpoints, which are deployment specific. When set, only these rules apply, so include all of the above.</td>
		</tr>
		<tr>
			<td>networkPolicy.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Enable the NetworkPolicy restricting ingress to the operator pods to the release namespace (plus the metrics and webhook rules below). The toolbox is not affected.</td>
		</tr>
		<tr>
			<td>networkPolicy.metrics</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true,
  "namespaceSelector": {},
  "podSelector": {}
}
</pre>
</td>
			<td>Allow ingress to the metrics port (when metrics are enabled).</td>
		</tr>
		<tr>
			<td>networkPolicy.metrics.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Add an ingress rule for the metrics port.</td>
		</tr>
		<tr>
			<td>networkPolicy.metrics.namespaceSelector</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Namespaces allowed to scrape the metrics port. `{}` selects all namespaces (the secure endpoint still requires an authorized token).</td>
		</tr>
		<tr>
			<td>networkPolicy.metrics.podSelector</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Optional podSelector further restricting the scrapers (e.g. Prometheus pods).</td>
		</tr>
		<tr>
			<td>nodeSelector</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Node selector for pod assignment.</td>
		</tr>
		<tr>
			<td>podAnnotations</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Annotations for the operator pods.</td>
		</tr>
		<tr>
			<td>podDisruptionBudget</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true,
  "maxUnavailable": 1,
  "minAvailable": null
}
</pre>
</td>
			<td>PodDisruptionBudget for the operator pods. The PDB is only rendered when enabled AND replicaCount > 1: with a single replica, a PDB either does nothing (maxUnavailable: 1) or blocks node drains (minAvailable: 1). The selector excludes the toolbox pods, which share the operator selector labels.</td>
		</tr>
		<tr>
			<td>podDisruptionBudget.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Enable the PodDisruptionBudget (only rendered when replicaCount > 1).</td>
		</tr>
		<tr>
			<td>podDisruptionBudget.maxUnavailable</td>
			<td>int</td>
			<td><pre lang="json">
1
</pre>
</td>
			<td>Maximum number of unavailable operator pods (number or percentage). Used when minAvailable is null.</td>
		</tr>
		<tr>
			<td>podDisruptionBudget.minAvailable</td>
			<td>string</td>
			<td><pre lang="json">
null
</pre>
</td>
			<td>Minimum number of available operator pods (number or percentage). When set, it takes precedence over maxUnavailable (a PDB accepts only one of them).</td>
		</tr>
		<tr>
			<td>podSecurityContext</td>
			<td>object</td>
			<td><pre lang="json">
{
  "runAsNonRoot": true,
  "seccompProfile": {
    "type": "RuntimeDefault"
  }
}
</pre>
</td>
			<td>Pod-level security context.</td>
		</tr>
		<tr>
			<td>podSecurityContext.runAsNonRoot</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Whether to run as a non-root user.</td>
		</tr>
		<tr>
			<td>podSecurityContext.seccompProfile.type</td>
			<td>string</td>
			<td><pre lang="json">
"RuntimeDefault"
</pre>
</td>
			<td>Type of seccomp profile to use.</td>
		</tr>
		<tr>
			<td>replicaCount</td>
			<td>int</td>
			<td><pre lang="json">
1
</pre>
</td>
			<td>Number of replicas for the operator deployment.</td>
		</tr>
		<tr>
			<td>resources</td>
			<td>object</td>
			<td><pre lang="json">
{
  "limits": {
    "memory": "512Mi"
  },
  "requests": {
    "cpu": "50m",
    "memory": "128Mi"
  }
}
</pre>
</td>
			<td>Resource limits and requests for the operator container. The operator runs Helm installs and many informers, so memory usage grows with the number of managed clusters. No CPU limit is set on purpose: CPU throttling slows down reconciliations and leader election renewals, while the request is enough to guarantee a fair share.</td>
		</tr>
		<tr>
			<td>resources.limits.memory</td>
			<td>string</td>
			<td><pre lang="json">
"512Mi"
</pre>
</td>
			<td>Memory limit for the operator.</td>
		</tr>
		<tr>
			<td>resources.requests.cpu</td>
			<td>string</td>
			<td><pre lang="json">
"50m"
</pre>
</td>
			<td>CPU request for the operator.</td>
		</tr>
		<tr>
			<td>resources.requests.memory</td>
			<td>string</td>
			<td><pre lang="json">
"128Mi"
</pre>
</td>
			<td>Memory request for the operator.</td>
		</tr>
		<tr>
			<td>securityContext</td>
			<td>object</td>
			<td><pre lang="json">
{
  "allowPrivilegeEscalation": false,
  "capabilities": {
    "drop": [
      "ALL"
    ]
  },
  "readOnlyRootFilesystem": true
}
</pre>
</td>
			<td>Container-level security context.</td>
		</tr>
		<tr>
			<td>securityContext.allowPrivilegeEscalation</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Whether to allow privilege escalation.</td>
		</tr>
		<tr>
			<td>securityContext.readOnlyRootFilesystem</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Whether to mount the container's root filesystem as read-only.</td>
		</tr>
		<tr>
			<td>serviceAccount</td>
			<td>object</td>
			<td><pre lang="json">
{
  "annotations": {},
  "create": true,
  "name": ""
}
</pre>
</td>
			<td>Service account configuration.</td>
		</tr>
		<tr>
			<td>serviceAccount.annotations</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Annotations to add to the service account.</td>
		</tr>
		<tr>
			<td>serviceAccount.create</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Specifies whether a service account should be created.</td>
		</tr>
		<tr>
			<td>serviceAccount.name</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>The name of the service account to use. If not set and create is true, a name is generated using the fullname template.</td>
		</tr>
		<tr>
			<td>tolerations</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Tolerations for pod assignment.</td>
		</tr>
		<tr>
			<td>toolbox</td>
			<td>object</td>
			<td><pre lang="json">
{
  "affinity": {},
  "enabled": false,
  "image": {
    "pullPolicy": "IfNotPresent",
    "repository": "ghcr.io/super-phenix/superphenix-toolbox",
    "tag": ""
  },
  "imagePullSecrets": [],
  "injectDatabaseCredentials": false,
  "nodeSelector": {},
  "podAnnotations": {},
  "podSecurityContext": {
    "seccompProfile": {
      "type": "RuntimeDefault"
    }
  },
  "resources": {
    "limits": {
      "memory": "256Mi"
    },
    "requests": {
      "cpu": "10m",
      "memory": "64Mi"
    }
  },
  "securityContext": {
    "allowPrivilegeEscalation": false,
    "capabilities": {
      "drop": [
        "ALL"
      ]
    }
  },
  "tolerations": []
}
</pre>
</td>
			<td>Superphenix toolbox configuration. The toolbox is an optional standalone Deployment deployed alongside the operator. It provides standard tooling (bash, jq, kubectl, helm, k9s, psql and more) and mounts the kubeconfig of every cluster managed by the operator, allowing administrators to access all clusters from a single container.</td>
		</tr>
		<tr>
			<td>toolbox.affinity</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Affinity rules for toolbox pod assignment.</td>
		</tr>
		<tr>
			<td>toolbox.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Enable the toolbox deployment. Disabled by default.</td>
		</tr>
		<tr>
			<td>toolbox.image.pullPolicy</td>
			<td>string</td>
			<td><pre lang="json">
"IfNotPresent"
</pre>
</td>
			<td>Pull policy for the toolbox image.</td>
		</tr>
		<tr>
			<td>toolbox.image.repository</td>
			<td>string</td>
			<td><pre lang="json">
"ghcr.io/super-phenix/superphenix-toolbox"
</pre>
</td>
			<td>Repository for the toolbox image.</td>
		</tr>
		<tr>
			<td>toolbox.image.tag</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Overrides the image tag whose default is the chart appVersion.</td>
		</tr>
		<tr>
			<td>toolbox.imagePullSecrets</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Secrets for pulling the toolbox image.</td>
		</tr>
		<tr>
			<td>toolbox.injectDatabaseCredentials</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Inject the database connection string as DATABASE_URL. When config.database.autoConnect is set, the value is the URI key of the postgres Secret. Otherwise it is built from config.database.</td>
		</tr>
		<tr>
			<td>toolbox.nodeSelector</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Node selector for toolbox pod assignment.</td>
		</tr>
		<tr>
			<td>toolbox.podAnnotations</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Annotations for the toolbox pods.</td>
		</tr>
		<tr>
			<td>toolbox.podSecurityContext</td>
			<td>object</td>
			<td><pre lang="json">
{
  "seccompProfile": {
    "type": "RuntimeDefault"
  }
}
</pre>
</td>
			<td>Pod-level security context for the toolbox. The toolbox image runs as root and writes to /root (an emptyDir), so runAsNonRoot is not forced.</td>
		</tr>
		<tr>
			<td>toolbox.resources</td>
			<td>object</td>
			<td><pre lang="json">
{
  "limits": {
    "memory": "256Mi"
  },
  "requests": {
    "cpu": "10m",
    "memory": "64Mi"
  }
}
</pre>
</td>
			<td>Resource limits and requests for the toolbox container.</td>
		</tr>
		<tr>
			<td>toolbox.securityContext</td>
			<td>object</td>
			<td><pre lang="json">
{
  "allowPrivilegeEscalation": false,
  "capabilities": {
    "drop": [
      "ALL"
    ]
  }
}
</pre>
</td>
			<td>Container-level security context for the toolbox. readOnlyRootFilesystem is not forced as interactive tools may write outside of /root.</td>
		</tr>
		<tr>
			<td>toolbox.tolerations</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Tolerations for toolbox pod assignment.</td>
		</tr>
		<tr>
			<td>topologySpreadConstraints</td>
			<td>list</td>
			<td><pre lang="json">
[]
</pre>
</td>
			<td>Topology spread constraints for the operator pods, passed through verbatim (string values support `tpl`). Entries without a `labelSelector` get one matching the operator pods only (the toolbox is excluded). Example:   - maxSkew: 1     topologyKey: kubernetes.io/hostname     whenUnsatisfiable: ScheduleAnyway</td>
		</tr>
		<tr>
			<td>webhook</td>
			<td>object</td>
			<td><pre lang="json">
{
  "certManager": {
    "enabled": false,
    "issuerRef": {}
  },
  "enabled": false,
  "failurePolicy": "Fail",
  "timeoutSeconds": 5
}
</pre>
</td>
			<td>Validating admission webhooks for Cluster and Project resources. When enabled, invalid changes are rejected at apply time instead of failing during reconciliation: Cluster version downgrades (or clearing spec.version) and Projects referencing non-existent availability zone Clusters. Requests are rejected while the operator is unavailable (see failurePolicy), and a Project applied in the same batch as its Cluster may need a retry.</td>
		</tr>
		<tr>
			<td>webhook.certManager</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": false,
  "issuerRef": {}
}
</pre>
</td>
			<td>Use cert-manager to issue the webhook serving certificate. When disabled, a self-signed CA and certificate are generated by Helm and kept across upgrades, which needs cluster access at render time (helm install/upgrade). GitOps tools that render without it, such as ArgoCD, must enable cert-manager: the chart refuses to render otherwise. This also applies to client-side dry runs (`helm upgrade --dry-run`, helm-diff): use `--dry-run=server`.</td>
		</tr>
		<tr>
			<td>webhook.certManager.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Enable cert-manager integration (requires cert-manager to be installed).</td>
		</tr>
		<tr>
			<td>webhook.certManager.issuerRef</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Issuer used for the webhook certificate. When empty, a self-signed Issuer is created. Example: {kind: ClusterIssuer, name: my-issuer}</td>
		</tr>
		<tr>
			<td>webhook.enabled</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Enable the validating admission webhooks.</td>
		</tr>
		<tr>
			<td>webhook.failurePolicy</td>
			<td>string</td>
			<td><pre lang="json">
"Fail"
</pre>
</td>
			<td>Failure policy of the webhooks ("Fail" or "Ignore"). With "Fail", Cluster updates and Project creations/updates are rejected while the operator is not reachable.</td>
		</tr>
		<tr>
			<td>webhook.timeoutSeconds</td>
			<td>int</td>
			<td><pre lang="json">
5
</pre>
</td>
			<td>Timeout in seconds for the API server to call the webhooks.</td>
		</tr>
	</tbody>
</table>

----------------------------------------------
Autogenerated from chart metadata using [helm-docs v1.14.2](https://github.com/norwoodj/helm-docs/releases/v1.14.2)