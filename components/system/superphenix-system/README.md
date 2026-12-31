# superphenix-system

![Version: 0.0.0](https://img.shields.io/badge/Version-0.0.0-informational?style=flat-square)  ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square)

This chart is the central piece of the Superphenix system installation.
It is responsible for installing and configuring all the necessary components on **all Superphenix clusters**, regardless of their role:

- **Management clusters**: host the Superphenix control plane (console, API, identity, database, ...).
- **Hyperconverged clusters**: combine storage and workload on the same nodes.
- **Storage clusters**: dedicated to storage workloads (Rook / Ceph).
- **Workload clusters**: dedicated to running virtualized workloads (KubeVirt).

While this chart could be used on its own, it is more likely to be used in conjunction with the [Superphenix Operator](https://github.com/superphenix/superphenix-operator).
In a normal Superphenix deployment, the operator is responsible for installing clusters through this chart, by passing it the desired configuration.

## How it works

For every entry in `.Values.apps` the chart renders a single Argo CD `Application` object. Whether an entry actually results in an `Application` depends on three inputs:

1. If the global switch `.Values.disableAll` is set to true `true`, nothing is deployed.
2. The per-app switch `.Values.apps.<name>.enabled` must be set to true.
3. The per-app `modes` list must match against the *effective mode* of the target cluster.

The effective mode is the concatenation of `.Values.cluster.deploymentTopology` and `.Values.cluster.type`, giving one of:

| deploymentTopology | type              | Effective mode              |
| ------------------ | ----------------- | --------------------------- |
| `Hyperconverged`   | *(empty)*         | `Hyperconverged`            |
| `Decoupled`        | `Storage`         | `DecoupledStorage`          |
| `Decoupled`        | `Workload`        | `DecoupledWorkload`         |
| *(empty)*          | `Management`      | `Management`                |

- If an application's `modes` list is empty or not specified, it is considered eligible for deployment in any effective mode (as long as it is enabled).
- If a list is provided, the application is deployed only if the cluster's effective mode is present in the list.

### Global overrides

A handful of top-level values act as blast-radius controls over every generated Application:

| Field                | Effect                                                                                                     |
| -------------------- | ---------------------------------------------------------------------------------------------------------- |
| `disableAll`         | Skip rendering every Application (useful for one-off maintenance).                                         |
| `forceManual`        | Force `syncPolicy.automated.enabled = false` on every Application, regardless of per-app `automation.enabled`. |
| `cleanupOnDeletion`  | Add the `resources-finalizer.argocd.argoproj.io` finalizer on every Application, forcing cascade delete.   |

### Helm parameters

Besides `values` (rendered as `valuesObject`), each app can declare a list of Helm `parameters`, passed to Argo CD as `spec.source.helm.parameters` (the equivalent of `helm --set`). Values go through `tpl`, like `values`.

This is mainly useful to **remove** a key coming from the upstream chart's defaults: a `null` in `valuesObject` is dropped before reaching Helm, whereas a parameter set to `"null"` deletes the key.

```yaml
apps:
  kubeovn:
    parameters:
      - name: "masterNodesLabels.kube-ovn/role"
        value: "null"
      # - name: "some.key"
      #   value: "123"
      #   forceString: true   # optional, keep the value as a string
```

### Version parity

Applications that omit `targetRevision` (or set it to `""`) inherit `Chart.AppVersion` — the tag of this Git repository. That keeps every Superphenix-owned component in lockstep with the release of this chart.

### Managed service networks

Managed services, such as databases, run on the IPv6-only `system-services` subnet (`fc00:100::/96`) of the `kubeovn` app instead of `ovn-default`. It is the main interface of the backends, and the secondary interface of the proxies, which also sit on a customer subnet.

- The `system-network` Admin ClusterNetworkPolicy targets pods labelled `superphenix.net/systemNetwork: dualHomed`. Over IPv6, it only lets them reach backends, DNS and the subnet gateway, and denies TCP, UDP and SCTP to every other address. They serve customers over IPv4 only. Customer security groups can't reopen what it denies.
- The `system-network-baseline` Baseline ClusterNetworkPolicy targets pods labelled `superphenix.net/systemNetwork: backend`. A backend that no NetworkPolicy selects can only reach the subnet gateway, which Kube-OVN checks at pod start, and its own node, which Kube-OVN allows before this tier.

Backends must have the `superphenix.net/systemNetwork: backend` and `superphenix.net/ignoreNetworkPolicies: "true"` labels, other pods on the subnet the `superphenix.net/systemNetwork: dualHomed` label. Both are enforced by `spx-policies`.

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
			<td>apps</td>
			<td>object</td>
			<td><pre lang="json">
{
  "alloy": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": false,
    "helm": {
      "chart": "alloy",
      "releaseName": "alloy"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "alloy-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "https://grafana.github.io/helm-charts",
    "targetRevision": "1.17.0",
    "values": {
      "alloy": {
        "clustering": {
          "enabled": true
        },
        "configMap": {
          "content": "loki.write \"default\" {\n  endpoint {\n    url       = \"http://loki.loki-system:3100/loki/api/v1/push\"\n    tenant_id = \"1\"\n    // Never drop logs while Loki is down (default is 10 retries), and retry often enough\n    // to flush the queue within the 15s Alloy has to drain it when it stops.\n    max_backoff_retries = 0\n    max_backoff_period  = \"10s\"\n  }\n}\n\n// Kernel logs, formatted by Talos as \"\u003cfacility\u003e: \u003clevel\u003e: [\u003ctimestamp\u003e]: \u003cmessage\u003e\"\nlocal.file_match \"kernel\" {\n  path_targets = [{\n    __path__  = \"/var/log/kernel.log\",\n    job       = \"kernel\",\n    node_name = sys.env(\"HOSTNAME\"),\n  }]\n}\n\nloki.source.file \"kernel\" {\n  targets    = local.file_match.kernel.targets\n  forward_to = [loki.process.kernel.receiver]\n}\n\nloki.process \"kernel\" {\n  stage.regex {\n    expression = `^(?P\u003cfacility\u003e\\S+):\\s+(?P\u003clevel\u003e\\S+): \\[(?P\u003cts\u003e[^\\]]+)\\]: (?P\u003cmsg\u003e.*)$`\n  }\n  stage.labels {\n    values = { facility = \"\", level = \"\" }\n  }\n  stage.timestamp {\n    source = \"ts\"\n    format = \"RFC3339Nano\"\n  }\n  stage.output {\n    source = \"msg\"\n  }\n  forward_to = [loki.write.default.receiver]\n}\n\n// Container logs, with the same labels as the ones set by Promtail\ndiscovery.kubernetes \"pods\" {\n  role = \"pod\"\n  selectors {\n    role  = \"pod\"\n    field = \"spec.nodeName=\" + sys.env(\"HOSTNAME\")\n  }\n}\n\ndiscovery.relabel \"pods\" {\n  targets = discovery.kubernetes.pods.targets\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_controller_name\"]\n    regex         = `([0-9a-z-.]+?)(-[0-9a-f]{8,10})?`\n    target_label  = \"__tmp_controller_name\"\n  }\n  rule {\n    source_labels = [\n      \"__meta_kubernetes_pod_label_app_kubernetes_io_name\",\n      \"__meta_kubernetes_pod_label_app\",\n      \"__tmp_controller_name\",\n      \"__meta_kubernetes_pod_name\",\n    ]\n    regex        = `^;*([^;]+)(;.*)?$`\n    target_label = \"app\"\n  }\n  rule {\n    source_labels = [\n      \"__meta_kubernetes_pod_label_app_kubernetes_io_instance\",\n      \"__meta_kubernetes_pod_label_instance\",\n    ]\n    regex        = `^;*([^;]+)(;.*)?$`\n    target_label = \"instance\"\n  }\n  rule {\n    source_labels = [\n      \"__meta_kubernetes_pod_label_app_kubernetes_io_component\",\n      \"__meta_kubernetes_pod_label_component\",\n    ]\n    regex        = `^;*([^;]+)(;.*)?$`\n    target_label = \"component\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_node_name\"]\n    target_label  = \"node_name\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_namespace\"]\n    target_label  = \"namespace\"\n  }\n  rule {\n    source_labels = [\"namespace\", \"app\"]\n    separator     = \"/\"\n    target_label  = \"job\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_name\"]\n    target_label  = \"pod\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_container_name\"]\n    target_label  = \"container\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_uid\", \"__meta_kubernetes_pod_container_name\"]\n    separator     = \"/\"\n    replacement   = \"/var/log/pods/*$1/*.log\"\n    target_label  = \"__path__\"\n  }\n  // The log directory of static pods is named after their config hash\n  rule {\n    source_labels = [\n      \"__meta_kubernetes_pod_annotationpresent_kubernetes_io_config_hash\",\n      \"__meta_kubernetes_pod_annotation_kubernetes_io_config_hash\",\n      \"__meta_kubernetes_pod_container_name\",\n    ]\n    separator    = \"/\"\n    regex        = \"true/(.*)\"\n    replacement  = \"/var/log/pods/*$1/*.log\"\n    target_label = \"__path__\"\n  }\n}\n\nlocal.file_match \"pods\" {\n  path_targets = discovery.relabel.pods.output\n}\n\nloki.source.file \"pods\" {\n  targets    = local.file_match.pods.targets\n  forward_to = [loki.process.pods.receiver]\n}\n\nloki.process \"pods\" {\n  stage.cri {}\n  forward_to = [loki.write.default.receiver]\n}\n\n// Kubernetes events, so they outlive the 1h retention of the API server.\n// Without clustering, every node would send its own copy.\nloki.source.kubernetes_events \"cluster\" {\n  job_name   = \"kubernetes-events\"\n  log_format = \"json\"\n  clustering {\n    enabled = true\n  }\n  forward_to = [loki.process.events.receiver]\n}\n\nloki.process \"events\" {\n  stage.json {\n    expressions = { type = \"\" }\n  }\n  stage.labels {\n    values = { type = \"\" }\n  }\n  forward_to = [loki.write.default.receiver]\n}\n"
        },
        "enableReporting": false,
        "mounts": {
          "extra": [
            {
              "mountPath": "/var/lib/alloy",
              "name": "storage"
            }
          ],
          "varlog": true
        },
        "securityContext": {
          "allowPrivilegeEscalation": false,
          "capabilities": {
            "drop": [
              "ALL"
            ]
          },
          "readOnlyRootFilesystem": true,
          "runAsGroup": 0,
          "runAsUser": 0
        },
        "storagePath": "/var/lib/alloy"
      },
      "controller": {
        "tolerations": [
          {
            "operator": "Exists"
          }
        ],
        "type": "daemonset",
        "volumes": {
          "extra": [
            {
              "hostPath": {
                "path": "/var/lib/alloy",
                "type": "DirectoryOrCreate"
              },
              "name": "storage"
            }
          ]
        }
      },
      "crds": {
        "create": false
      },
      "rbac": {
        "clusterRules": [
          {
            "nonResourceURLs": [
              "/metrics"
            ],
            "verbs": [
              "get"
            ]
          }
        ],
        "rules": [
          {
            "apiGroups": [
              ""
            ],
            "resources": [
              "pods",
              "events"
            ],
            "verbs": [
              "get",
              "list",
              "watch"
            ]
          }
        ]
      },
      "serviceMonitor": {
        "enabled": true
      }
    },
    "wave": "100"
  },
  "cdi": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "cdi",
      "releaseName": "cdi"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "cdi-system",
    "repoURL": "oci://ghcr.io/super-phenix/charts/cdi",
    "targetRevision": "0.1.0",
    "wave": "5"
  },
  "ceph-csi-drivers": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": false,
    "helm": {
      "chart": "ceph-csi-drivers",
      "releaseName": "ceph-csi-drivers"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "rook-system",
    "repoURL": "https://ceph.github.io/ceph-csi-operator",
    "targetRevision": "1.1.0",
    "values": {
      "drivers": {
        "cephfs": {
          "enabled": false
        },
        "nfs": {
          "enabled": false
        },
        "nvmeof": {
          "enabled": false
        },
        "rbd": {
          "controllerPlugin": {
            "hostNetwork": true,
            "priorityClassName": "system-cluster-critical"
          },
          "deployCsiAddons": true,
          "enabled": true,
          "generateOMapInfo": true,
          "imageSet": {
            "name": "rook-csi-operator-image-set-configmap"
          },
          "name": "rook-system.rbd.csi.ceph.com",
          "nodePlugin": {
            "priorityClassName": "system-node-critical"
          }
        }
      },
      "operatorConfig": {
        "namespace": "rook-system"
      }
    },
    "wave": "-4"
  },
  "cert-manager": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "cert-manager",
      "releaseName": "cert-manager"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "cert-manager-system",
    "repoURL": "https://charts.jetstack.io",
    "targetRevision": "1.21.3",
    "values": {
      "crds": {
        "enabled": true
      },
      "enableCertificateOwnerRef": true,
      "extraObjects": [
        "apiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata:\n  name: letsencrypt\nspec:\n  acme:\n    # The ACME server URL\n    server: https://acme-v02.api.letsencrypt.org/directory\n\n    # Name of a secret used to store the ACME account private key\n    privateKeySecretRef:\n      name: letsencrypt\n\n    # Enable the HTTP-01 challenge provider\n    solvers:\n    - http01:\n        ingress: {}\n",
        "apiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata:\n  name: selfsigned\nspec:\n  selfSigned: {}\n"
      ],
      "prometheus": {
        "servicemonitor": {
          "enabled": true
        }
      }
    },
    "wave": "-10"
  },
  "cilium": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "cilium",
      "releaseName": "cilium"
    },
    "modes": [
      "DecoupledStorage"
    ],
    "namespace": "kube-system",
    "repoURL": "https://helm.cilium.io/",
    "targetRevision": "1.20.4",
    "values": {
      "cgroup": {
        "autoMount": {
          "enabled": false
        },
        "hostRoot": "/sys/fs/cgroup"
      },
      "envoy": {
        "enabled": false
      },
      "hubble": {
        "enabled": false
      },
      "ipam": {
        "mode": "kubernetes"
      },
      "ipv4": {
        "enabled": true
      },
      "ipv6": {
        "enabled": true
      },
      "k8s": {
        "requireIPv4PodCIDR": true,
        "requireIPv6PodCIDR": true
      },
      "k8sServiceHost": "localhost",
      "k8sServicePort": 7445,
      "kubeProxyReplacement": true,
      "prometheus": {
        "enabled": true
      },
      "securityContext": {
        "capabilities": {
          "ciliumAgent": [
            "CHOWN",
            "KILL",
            "NET_ADMIN",
            "NET_RAW",
            "IPC_LOCK",
            "SYS_ADMIN",
            "SYS_RESOURCE",
            "DAC_OVERRIDE",
            "FOWNER",
            "SETGID",
            "SETUID"
          ],
          "cleanCiliumState": [
            "NET_ADMIN",
            "SYS_ADMIN",
            "SYS_RESOURCE"
          ]
        }
      }
    },
    "wave": "-100"
  },
  "cluster-api-operator": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "cluster-api-operator",
      "releaseName": "cluster-api-operator"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "capi-operator-system",
    "repoURL": "https://kubernetes-sigs.github.io/cluster-api-operator",
    "targetRevision": "0.29.0",
    "values": {
      "bootstrap": {
        "kubeadm": {
          "version": "v1.13.8"
        }
      },
      "controlPlane": {
        "kamaji": {
          "version": "v0.21.0"
        }
      },
      "core": {
        "cluster-api": {
          "version": "v1.13.8"
        }
      },
      "infrastructure": {
        "kubevirt": {
          "version": "v0.11.2"
        }
      }
    },
    "wave": "15"
  },
  "cnpg": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": false,
    "helm": {
      "chart": "cloudnative-pg",
      "releaseName": "cnpg"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "cnpg-system",
    "repoURL": "https://cloudnative-pg.github.io/charts",
    "targetRevision": "0.29.1",
    "wave": "5"
  },
  "coredns": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": [
        "SkipDryRunOnMissingResource=true"
      ]
    },
    "enabled": true,
    "helm": {
      "chart": "coredns",
      "releaseName": "coredns"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "coredns-system",
    "repoURL": "https://coredns.github.io/helm",
    "targetRevision": "1.50.4",
    "values": {
      "prometheus": {
        "monitor": {
          "enabled": true
        },
        "service": {
          "enabled": true
        }
      },
      "replicaCount": 2,
      "service": {
        "clusterIP": "fd00:100:ffff::a",
        "clusterIPs": [
          "fd00:100:ffff::a",
          "10.16.0.10"
        ],
        "ipFamilyPolicy": "RequireDualStack"
      }
    },
    "wave": "-100"
  },
  "csi-addons": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "csi-addons",
      "releaseName": "csi-addons"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload",
      "DecoupledStorage"
    ],
    "namespace": "csi-addons-system",
    "path": ".",
    "repoURL": "oci://ghcr.io/super-phenix/charts/csi-addons",
    "targetRevision": "0.14.0",
    "wave": "0"
  },
  "csi-snapshotter": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "external-snapshotter",
      "releaseName": "external-snapshotter"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload",
      "DecoupledStorage"
    ],
    "namespace": "csi-snapshotter-system",
    "path": ".",
    "repoURL": "oci://ghcr.io/super-phenix/charts/external-snapshotter",
    "targetRevision": "8.7.0",
    "wave": "0"
  },
  "etcd-operator": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "etcd-operator",
      "releaseName": "etcd-operator"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "etcd-operator-system",
    "repoURL": "ghcr.io/cozystack/charts",
    "targetRevision": "0.5.3",
    "values": {
      "etcdOperator": {
        "vpa": {
          "enabled": false
        }
      },
      "kubeRbacProxy": {
        "vpa": {
          "enabled": false
        }
      }
    },
    "wave": "5"
  },
  "gateway-api": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "directory": {
      "recurse": true
    },
    "enabled": true,
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload",
      "DecoupledStorage"
    ],
    "namespace": "kube-system",
    "path": "config/crd/standard",
    "repoURL": "https://github.com/kubernetes-sigs/gateway-api.git",
    "targetRevision": "v1.6.1",
    "wave": "0"
  },
  "idrac-exporter": {
    "automation": {
      "enabled": true,
      "prune": true,
      "selfHeal": true
    },
    "enabled": false,
    "helm": {
      "chart": "idrac-exporter",
      "releaseName": "idrac-exporter",
      "values": {}
    },
    "modes": [
      "Management"
    ],
    "repoURL": "https://mrlhansen.github.io/idrac_exporter",
    "targetRevision": "2.6.1"
  },
  "kaas-controller": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "kaas-controller",
      "releaseName": "kaas-controller"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kaas-system",
    "repoURL": "ghcr.io/super-phenix/charts",
    "targetRevision": "",
    "wave": "15"
  },
  "kaas-datastore": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "kaas-datastore",
      "releaseName": "kaas-datastore"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kaas-datastore-system",
    "repoURL": "ghcr.io/super-phenix/charts",
    "targetRevision": "",
    "values": {
      "dataStores": {
        "default": {
          "version": "3.6.7"
        }
      }
    },
    "wave": "5"
  },
  "kamaji": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "kamaji",
      "releaseName": "kamaji"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kamaji-system",
    "repoURL": "harbor.agoracalyce.net/spx-helm",
    "targetRevision": "26.9.30",
    "values": {
      "affinity": {
        "podAntiAffinity": {
          "preferredDuringSchedulingIgnoredDuringExecution": [
            {
              "podAffinityTerm": {
                "labelSelector": {
                  "matchLabels": {
                    "app.kubernetes.io/name": "kamaji"
                  }
                },
                "topologyKey": "kubernetes.io/hostname"
              },
              "weight": 1
            }
          ]
        }
      },
      "defaultDatastoreName": "default",
      "extraArgs": [
        "--certificate-expiration-deadline=336h"
      ],
      "image": {
        "tag": "26.9.5-edge"
      },
      "kamaji-etcd": {
        "deploy": false
      },
      "resources": {
        "limits": {
          "cpu": "1000m",
          "memory": "2Gi"
        },
        "requests": {
          "cpu": "100m",
          "memory": "200Mi"
        }
      }
    },
    "wave": "10"
  },
  "kratos": {
    "automation": {
      "enabled": true,
      "prune": true,
      "selfHeal": true
    },
    "enabled": true,
    "helm": {
      "chart": "kratos",
      "releaseName": "kratos"
    },
    "modes": [
      "Management"
    ],
    "repoURL": "https://k8s.ory.sh/helm/charts",
    "targetRevision": "0.43.1",
    "values": {
      "globalSecret": "change-me-to-something-random-at-least-16-char-long",
      "ingress": {
        "public": {
          "annotations": {
            "nginx.ingress.kubernetes.io/rewrite-target": "/$2"
          },
          "enabled": true,
          "hosts": [
            {
              "host": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
              "paths": [
                {
                  "path": "/accounts(/|$)(.*)",
                  "pathType": "ImplementationSpecific"
                }
              ]
            }
          ],
          "tls": [
            {
              "hosts": [
                "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
              ],
              "secretName": "kratos-public-tls"
            }
          ]
        }
      },
      "kratos": {
        "automigration": {
          "enabled": true
        },
        "config": {
          "cookies": {
            "domain": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
            "same_site": "Strict"
          },
          "courier": {
            "smtp": {
              "connection_uri": "smtps://dummy@example.org:password@localhost:465/",
              "from_address": "superphenix@example.org",
              "from_name": "Superphenix Console"
            }
          },
          "dsn": "postgres://superphenix:{{ $.Values.apps.postgres.values.auth.password }}@postgres.{{ $.Release.Namespace }}.svc:5432/kratos?sslmode=disable",
          "identity": {
            "default_schema_id": "default",
            "schemas": [
              {
                "id": "default",
                "url": "file:///etc/config/identity.default.schema.json"
              }
            ]
          },
          "secrets": {
            "cipher": [
              "{{ printf \"%s-%s\" (index $.Values.apps \"kratos\").values.globalSecret \"cipher\" | sha256sum | trunc 32 }}"
            ],
            "cookie": [
              "{{ printf \"%s-%s\" (index $.Values.apps \"kratos\").values.globalSecret \"cookie\" | sha256sum | trunc 32 }}"
            ],
            "default": [
              "{{ printf \"%s-%s\" (index $.Values.apps \"kratos\").values.globalSecret \"default\" | sha256sum | trunc 32 }}"
            ]
          },
          "selfservice": {
            "allowed_return_urls": [
              "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/"
            ],
            "default_browser_return_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/",
            "flows": {
              "error": {
                "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/error"
              },
              "login": {
                "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/login"
              },
              "recovery": {
                "after": {
                  "hooks": [
                    {
                      "hook": "revoke_active_sessions"
                    }
                  ]
                },
                "enabled": true,
                "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/recovery"
              },
              "registration": {
                "after": {
                  "code": {
                    "hooks": [
                      {
                        "hook": "show_verification_ui"
                      }
                    ]
                  },
                  "password": {
                    "hooks": [
                      {
                        "hook": "show_verification_ui"
                      }
                    ]
                  },
                  "webauthn": {
                    "hooks": [
                      {
                        "hook": "show_verification_ui"
                      }
                    ]
                  }
                },
                "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/registration"
              },
              "settings": {
                "privileged_session_max_age": "15m",
                "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/settings"
              },
              "verification": {
                "enabled": false,
                "lifespan": "1h",
                "notify_unknown_recipients": false,
                "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/verification",
                "use": "code"
              }
            },
            "methods": {
              "code": {
                "config": {
                  "lifespan": "15m"
                },
                "enabled": true
              }
            }
          },
          "serve": {
            "public": {
              "base_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/accounts",
              "cors": {
                "allow_credentials": true,
                "allowed_headers": [
                  "Authorization",
                  "Cookie",
                  "Content-Type",
                  "Max-Age",
                  "X-Session-Token",
                  "X-XSRF-TOKEN",
                  "X-CSRF-TOKEN"
                ],
                "allowed_methods": [
                  "POST",
                  "GET",
                  "PUT",
                  "PATCH",
                  "DELETE"
                ],
                "allowed_origins": [
                  "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
                ],
                "enabled": true,
                "exposed_headers": [
                  "Content-Type",
                  "Set-Cookie"
                ]
              },
              "request_log": {
                "disable_for_health": true
              }
            }
          }
        },
        "identitySchemas": {
          "identity.default.schema.json": "{\n  \"$id\": \"https://schemas.ory.sh/presets/kratos/identity.email.schema.json\",\n  \"$schema\": \"http://json-schema.org/draft-07/schema#\",\n  \"title\": \"Person\",\n  \"type\": \"object\",\n  \"properties\": {\n    \"traits\": {\n      \"type\": \"object\",\n      \"properties\": {\n        \"email\": {\n          \"type\": \"string\",\n          \"format\": \"email\",\n          \"title\": \"Email\",\n          \"ory.sh/kratos\": {\n            \"credentials\": {\n              \"password\": {\n                \"identifier\": true\n              },\n              \"totp\": {\n                \"account_name\": true\n              },\n              \"webauthn\": {\n                \"identifier\": true\n              }\n            },\n            \"recovery\": {\n              \"via\": \"email\"\n            },\n            \"verification\": {\n              \"via\": \"email\"\n            }\n          }\n        },\n        \"name\": {\n          \"type\": \"object\",\n          \"properties\": {\n            \"first\": {\n              \"type\": \"string\",\n              \"title\": \"First name\"\n            },\n            \"last\": {\n              \"type\": \"string\",\n              \"title\": \"Last name\"\n            }\n          }\n        }\n      },\n      \"required\": [\"email\"],\n      \"additionalProperties\": false\n    }\n  }\n}\n"
        }
      },
      "secret": {
        "enableDefaultAnnotations": false,
        "extraAnnotations": {
          "argocd.argoproj.io/hook": "PreSync",
          "argocd.argoproj.io/sync-wave": "-10"
        }
      }
    }
  },
  "kubeovn": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "kube-ovn-v2",
      "releaseName": "kube-ovn"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kube-system",
    "parameters": [
      {
        "name": "masterNodesLabels.kube-ovn/role",
        "value": "null"
      }
    ],
    "repoURL": "oci://ghcr.io/kubeovn/charts/kube-ovn-v2",
    "targetRevision": "v1.16.22",
    "values": {
      "apiNad": {
        "enabled": true
      },
      "extraObjects": [
        {
          "apiVersion": "kubeovn.io/v1",
          "kind": "Subnet",
          "metadata": {
            "name": "system-blackhole"
          },
          "spec": {
            "acls": [
              {
                "action": "drop",
                "direction": "from-lport",
                "match": "ip"
              },
              {
                "action": "drop",
                "direction": "to-lport",
                "match": "ip"
              }
            ],
            "cidrBlock": "fd00:666::/64",
            "disableGatewayCheck": true,
            "protocol": "IPv6",
            "provider": "system-blackhole.kube-system.ovn",
            "vpc": "system-blackhole-vpc"
          }
        },
        {
          "apiVersion": "kubeovn.io/v1",
          "kind": "Vpc",
          "metadata": {
            "name": "system-blackhole-vpc"
          },
          "spec": {}
        },
        {
          "apiVersion": "k8s.cni.cncf.io/v1",
          "kind": "NetworkAttachmentDefinition",
          "metadata": {
            "name": "system-blackhole",
            "namespace": "kube-system"
          },
          "spec": {
            "config": "{ \"cniVersion\": \"0.3.0\", \"type\": \"kube-ovn\", \"server_socket\": \"/run/openvswitch/kube-ovn-daemon.sock\", \"provider\": \"system-blackhole.kube-system.ovn\" }"
          }
        },
        {
          "apiVersion": "kubeovn.io/v1",
          "kind": "Subnet",
          "metadata": {
            "name": "system-isolated-egress"
          },
          "spec": {
            "allowEWTraffic": false,
            "cidrBlock": "10.32.0.0/16,fd00:110::/64",
            "gatewayType": "distributed",
            "mtu": 1380,
            "natOutgoing": true,
            "protocol": "Dual",
            "provider": "system-isolated-egress.kube-system.ovn",
            "vpc": "ovn-cluster"
          }
        },
        {
          "apiVersion": "k8s.cni.cncf.io/v1",
          "kind": "NetworkAttachmentDefinition",
          "metadata": {
            "name": "system-isolated-egress",
            "namespace": "kube-system"
          },
          "spec": {
            "config": "{ \"cniVersion\": \"0.3.0\", \"type\": \"kube-ovn\", \"server_socket\": \"/run/openvswitch/kube-ovn-daemon.sock\", \"provider\": \"system-isolated-egress.kube-system.ovn\" }"
          }
        },
        {
          "apiVersion": "kubeovn.io/v1",
          "kind": "Subnet",
          "metadata": {
            "name": "system-services"
          },
          "spec": {
            "cidrBlock": "fc00:100::/96",
            "gateway": "fc00:100::1",
            "protocol": "IPv6",
            "provider": "system-services.kube-system.ovn",
            "vpc": "ovn-cluster"
          }
        },
        {
          "apiVersion": "k8s.cni.cncf.io/v1",
          "kind": "NetworkAttachmentDefinition",
          "metadata": {
            "name": "system-services",
            "namespace": "kube-system"
          },
          "spec": {
            "config": "{ \"cniVersion\": \"0.3.0\", \"type\": \"kube-ovn\", \"server_socket\": \"/run/openvswitch/kube-ovn-daemon.sock\", \"provider\": \"system-services.kube-system.ovn\" }"
          }
        },
        {
          "apiVersion": "policy.networking.k8s.io/v1alpha2",
          "kind": "ClusterNetworkPolicy",
          "metadata": {
            "name": "system-network"
          },
          "spec": {
            "egress": [
              {
                "action": "Pass",
                "name": "system-services",
                "to": [
                  {
                    "pods": {
                      "namespaceSelector": {},
                      "podSelector": {
                        "matchLabels": {
                          "superphenix.net/systemNetwork": "backend"
                        }
                      }
                    }
                  },
                  {
                    "networks": [
                      "fc00:100::1/128"
                    ]
                  }
                ]
              },
              {
                "action": "Pass",
                "name": "cluster-dns",
                "ports": [
                  {
                    "portNumber": {
                      "port": 53,
                      "protocol": "UDP"
                    }
                  },
                  {
                    "portNumber": {
                      "port": 53,
                      "protocol": "TCP"
                    }
                  }
                ],
                "to": [
                  {
                    "networks": [
                      "fd00:100::/96"
                    ]
                  }
                ]
              },
              {
                "action": "Deny",
                "name": "ipv6",
                "ports": [
                  {
                    "portRange": {
                      "end": 65535,
                      "protocol": "TCP",
                      "start": 1
                    }
                  },
                  {
                    "portRange": {
                      "end": 65535,
                      "protocol": "UDP",
                      "start": 1
                    }
                  },
                  {
                    "portRange": {
                      "end": 65535,
                      "protocol": "SCTP",
                      "start": 1
                    }
                  }
                ],
                "to": [
                  {
                    "networks": [
                      "::/0"
                    ]
                  }
                ]
              }
            ],
            "priority": 10,
            "subject": {
              "pods": {
                "namespaceSelector": {},
                "podSelector": {
                  "matchLabels": {
                    "superphenix.net/systemNetwork": "dualHomed"
                  }
                }
              }
            },
            "tier": "Admin"
          }
        },
        {
          "apiVersion": "policy.networking.k8s.io/v1alpha2",
          "kind": "ClusterNetworkPolicy",
          "metadata": {
            "name": "system-network-baseline"
          },
          "spec": {
            "egress": [
              {
                "action": "Accept",
                "name": "gateway",
                "to": [
                  {
                    "networks": [
                      "fc00:100::1/128"
                    ]
                  }
                ]
              },
              {
                "action": "Deny",
                "name": "default-deny",
                "to": [
                  {
                    "networks": [
                      "0.0.0.0/0",
                      "::/0"
                    ]
                  }
                ]
              }
            ],
            "ingress": [
              {
                "action": "Deny",
                "from": [
                  {
                    "namespaces": {}
                  }
                ],
                "name": "default-deny"
              }
            ],
            "priority": 10,
            "subject": {
              "pods": {
                "namespaceSelector": {},
                "podSelector": {
                  "matchLabels": {
                    "superphenix.net/systemNetwork": "backend"
                  }
                }
              }
            },
            "tier": "Baseline"
          }
        }
      ],
      "features": {
        "ENABLE_ANP": true,
        "enableNetworkPolicies": true
      },
      "masterNodes": "invalid,invalid,invalid",
      "masterNodesLabels": {
        "node-role.kubernetes.io/control-plane": ""
      },
      "natGw": {
        "namePrefix": "nat-gateway"
      },
      "networking": {
        "join": {
          "cidr": {
            "v4": "100.64.0.0/12",
            "v6": "fd00:100:64::/112"
          }
        },
        "pods": {
          "cidr": {
            "v4": "10.0.0.0/12",
            "v6": "fd00:100:0000:0::/96"
          },
          "gateways": {
            "v4": "10.0.0.1",
            "v6": "fd00:100:0000:0::1"
          }
        },
        "services": {
          "cidr": {
            "v4": "10.16.0.0/12",
            "v6": "fd00:100:ffff:0::/112"
          }
        },
        "stack": "Dual"
      },
      "ovsOvn": {
        "disableModulesManagement": true,
        "ovnDirectory": "/var/lib/ovn",
        "ovsDirectory": "/var/lib/openvswitch"
      },
      "validatingWebhook": {
        "enabled": false
      }
    },
    "wave": "-100"
  },
  "kubevirt": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "directory": {
      "recurse": true
    },
    "enabled": true,
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kubevirt-system",
    "path": "v1.7.3/",
    "repoURL": "https://github.com/super-phenix/kubevirt-manifests.git",
    "targetRevision": "HEAD",
    "wave": "5"
  },
  "kubevirt-config": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "kubevirt",
      "releaseName": "kubevirt-config"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kubevirt-system",
    "repoURL": "oci://ghcr.io/super-phenix/charts/kubevirt",
    "targetRevision": "0.1.0",
    "values": {
      "config": {
        "configuration": {
          "autoCPULimitNamespaceLabelSelector": {
            "matchExpressions": [
              {
                "key": "superphenix.net/projectID",
                "operator": "Exists"
              }
            ]
          },
          "cpuModel": "Broadwell-noTSX-IBRS",
          "developerConfiguration": {
            "cpuAllocationRatio": 10,
            "featureGates": [
              "BlockVolume",
              "ExpandDisks",
              "Snapshot",
              "HotplugVolumes",
              "GPU",
              "DisableMDEVConfiguration"
            ],
            "memoryOvercommit": 200
          },
          "evictionStrategy": "LiveMigrate",
          "ksmConfiguration": {
            "nodeLabelSelector": {}
          },
          "migrations": {
            "allowAutoConverge": true,
            "allowPostCopy": false,
            "allowWorkloadDisruption": false,
            "bandwidthPerMigration": "64Mi",
            "completionTimeoutPerGiB": 120,
            "parallelMigrationsPerCluster": 10,
            "parallelOutboundMigrationsPerNode": 10,
            "progressTimeout": 150
          },
          "network": {
            "binding": {
              "managedtap": {
                "domainAttachmentType": "managedTap"
              }
            }
          },
          "virtualMachineInstancesPerNode": 100,
          "vmRolloutStrategy": "LiveUpdate"
        },
        "imagePullPolicy": "IfNotPresent",
        "monitorAccount": "prometheus-kube-prometheus-prometheus",
        "monitorNamespace": "prometheus-system",
        "serviceMonitorNamespace": "kubevirt",
        "workloadUpdateStrategy": {
          "workloadUpdateMethods": [
            "LiveMigrate"
          ]
        }
      }
    },
    "wave": "5"
  },
  "local-path-provisioner": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": false,
    "helm": {
      "chart": "local-path-provisioner",
      "releaseName": "local-path-provisioner"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "local-storage-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "oci://ghcr.io/rancher/local-path-provisioner/charts/local-path-provisioner",
    "targetRevision": "0.0.37",
    "values": {
      "storageClass": {
        "defaultClass": false,
        "name": "local-path",
        "nodePathmap": [
          {
            "node": "DEFAULT_PATH_FOR_NON_LISTED_NODES",
            "paths": [
              "/var/local-path-provisioner"
            ]
          }
        ]
      }
    },
    "wave": "0"
  },
  "loki": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": false,
    "helm": {
      "chart": "loki",
      "releaseName": "loki"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "loki-system",
    "repoURL": "https://grafana.github.io/helm-charts",
    "targetRevision": "6.43.0",
    "values": {
      "backend": {
        "replicas": 0
      },
      "bloomCompactor": {
        "replicas": 0
      },
      "bloomGateway": {
        "replicas": 0
      },
      "chunksCache": {
        "enabled": false
      },
      "compactor": {
        "replicas": 0
      },
      "deploymentMode": "SingleBinary",
      "distributor": {
        "replicas": 0
      },
      "gateway": {
        "enabled": false
      },
      "global": {
        "clusterDomain": "",
        "dnsNamespace": "kube-system",
        "dnsService": "coredns"
      },
      "indexGateway": {
        "replicas": 0
      },
      "ingester": {
        "replicas": 0
      },
      "loki": {
        "auth_enabled": true,
        "commonConfig": {
          "replication_factor": 1
        },
        "compactor": {
          "compaction_interval": "10m",
          "delete_request_store": "filesystem",
          "retention_delete_delay": "2h",
          "retention_delete_worker_count": 150,
          "retention_enabled": true
        },
        "limits_config": {
          "retention_period": "14d"
        },
        "schemaConfig": {
          "configs": [
            {
              "from": "2024-12-01",
              "index": {
                "period": "24h",
                "prefix": "loki_index_"
              },
              "object_store": "filesystem",
              "schema": "v13",
              "store": "tsdb"
            }
          ]
        },
        "storage": {
          "type": "filesystem"
        }
      },
      "lokiCanary": {
        "enabled": false
      },
      "minio": {
        "enabled": false
      },
      "monitoring": {
        "serviceMonitor": {
          "enabled": true
        }
      },
      "querier": {
        "replicas": 0
      },
      "queryFrontend": {
        "replicas": 0
      },
      "queryScheduler": {
        "replicas": 0
      },
      "read": {
        "replicas": 0
      },
      "resultsCache": {
        "enabled": false
      },
      "singleBinary": {
        "persistence": {
          "enableStatefulSetAutoDeletePVC": false,
          "size": "50Gi"
        },
        "replicas": 1
      },
      "test": {
        "enabled": false
      },
      "write": {
        "replicas": 0
      }
    },
    "wave": "100"
  },
  "metrics-server": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "metrics-server",
      "releaseName": "metrics-server"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "metrics-server-system",
    "repoURL": "https://kubernetes-sigs.github.io/metrics-server/",
    "targetRevision": "3.14.0",
    "values": {
      "defaultArgs": [
        "--cert-dir=/tmp",
        "--kubelet-preferred-address-types=InternalIP,ExternalIP,Hostname",
        "--kubelet-use-node-status-port",
        "--kubelet-insecure-tls",
        "--metric-resolution=15s"
      ],
      "metrics": {
        "enabled": true
      },
      "replicas": 3,
      "serviceMonitor": {
        "enabled": true
      }
    },
    "wave": "-10"
  },
  "misc": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": [
        "SkipDryRunOnMissingResource=true"
      ]
    },
    "enabled": true,
    "helm": {
      "chart": "misc",
      "releaseName": "misc"
    },
    "namespace": "default",
    "repoURL": "ghcr.io/super-phenix/charts",
    "targetRevision": "0.0.0",
    "values": {
      "effectiveMode": "{{ include \"superphenix-system.effectiveMode\" . }}",
      "modes": {
        "external-subnet": [
          "Hyperconverged",
          "DecoupledWorkload"
        ],
        "external-subnet-nad": [
          "Hyperconverged",
          "DecoupledWorkload"
        ]
      },
      "objects": {
        "external-subnet": {
          "apiVersion": "kubeovn.io/v1",
          "kind": "Subnet",
          "metadata": {
            "name": "external-subnet"
          },
          "spec": {
            "cidrBlock": "192.168.1.0/24",
            "excludeIps": [
              "192.168.1.0..192.168.1.200",
              "192.168.1.254"
            ],
            "gateway": "192.168.1.254",
            "protocol": "IPv4",
            "provider": "external-subnet.kube-system"
          }
        },
        "external-subnet-nad": {
          "apiVersion": "k8s.cni.cncf.io/v1",
          "kind": "NetworkAttachmentDefinition",
          "metadata": {
            "name": "external-subnet",
            "namespace": "kube-system"
          },
          "spec": {
            "config": "{ \"cniVersion\": \"0.3.0\", \"type\": \"macvlan\", \"master\": \"enp0s31f6\", \"mode\": \"bridge\", \"ipam\": { \"type\": \"kube-ovn\", \"server_socket\": \"/run/openvswitch/kube-ovn-daemon.sock\", \"provider\": \"external-subnet.kube-system\" } }"
          }
        }
      }
    },
    "wave": "100"
  },
  "multus": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "multus",
      "releaseName": "multus"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kube-system",
    "repoURL": "oci://ghcr.io/super-phenix/charts/multus",
    "targetRevision": "0.1.0",
    "values": {
      "tolerations": [
        {
          "effect": "NoSchedule",
          "operator": "Exists"
        },
        {
          "effect": "NoExecute",
          "operator": "Exists"
        }
      ]
    },
    "wave": "-100"
  },
  "network-policy-api-v1alpha1": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kube-system",
    "path": "config/crd/experimental",
    "repoURL": "https://github.com/kubernetes-sigs/network-policy-api.git",
    "targetRevision": "v0.1.8",
    "wave": "-110"
  },
  "network-policy-api-v1alpha2": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kube-system",
    "path": "config/crd/experimental",
    "repoURL": "https://github.com/kubernetes-sigs/network-policy-api.git",
    "targetRevision": "3910463a568629fe7e22688451eceaa47759c7a9",
    "wave": "-110"
  },
  "permify": {
    "automation": {
      "enabled": true,
      "prune": true,
      "selfHeal": true
    },
    "enabled": true,
    "helm": {
      "chart": "permify",
      "releaseName": "permify"
    },
    "modes": [
      "Management"
    ],
    "repoURL": "https://permify.github.io/helm-charts",
    "targetRevision": "0.3.9",
    "values": {
      "app": {
        "database": {
          "engine": "postgres",
          "garbage_collection": {
            "enabled": false
          },
          "uri": "postgres://superphenix:{{ (index $.Values.apps \"postgres\").values.auth.password }}@postgres.{{ $.Release.Namespace }}:5432/permify"
        },
        "distributed": {
          "address": "permify.{{ $.Release.Namespace }}.svc:5000",
          "enabled": false,
          "port": 5000
        }
      },
      "replicaCount": 1
    }
  },
  "policies": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "spx-policies",
      "releaseName": "spx-policies"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "kube-system",
    "repoURL": "oci://ghcr.io/super-phenix/charts/spx-policies",
    "targetRevision": ""
  },
  "postgres": {
    "automation": {
      "enabled": true,
      "prune": true,
      "selfHeal": true
    },
    "enabled": true,
    "helm": {
      "chart": "postgres",
      "releaseName": "postgres"
    },
    "modes": [
      "Management"
    ],
    "repoURL": "oci://registry-1.docker.io/cloudpirates/postgres",
    "targetRevision": "0.19.12",
    "values": {
      "auth": {
        "database": "superphenix",
        "password": "changeme!",
        "username": "superphenix"
      },
      "initdb": {
        "scripts": {
          "setup.sql": "CREATE DATABASE kratos;\nCREATE DATABASE permify;\nGRANT ALL PRIVILEGES ON DATABASE kratos TO superphenix;\nGRANT ALL PRIVILEGES ON DATABASE permify TO superphenix;\n"
        }
      },
      "persistence": {
        "size": "8Gi"
      }
    }
  },
  "prometheus-stack": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": [
        "ServerSideApply=true"
      ]
    },
    "enabled": true,
    "helm": {
      "chart": "kube-prometheus-stack",
      "releaseName": "prometheus"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "prometheus-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "https://prometheus-community.github.io/helm-charts",
    "targetRevision": "93.1.1",
    "values": {
      "alertmanager": {
        "enabled": false
      },
      "defaultRules": {
        "create": false
      },
      "grafana": {
        "additionalDataSources": [
          {
            "editable": false,
            "jsonData": {
              "httpHeaderName1": "X-Scope-OrgID"
            },
            "name": "Loki",
            "secureJsonData": {
              "httpHeaderValue1": "1"
            },
            "type": "loki",
            "url": "http://loki.loki-system:3100"
          }
        ],
        "adminPassword": "",
        "dashboardProviders": {
          "dashboardproviders.yaml": {
            "apiVersion": 1,
            "providers": [
              {
                "disableDeletion": false,
                "editable": true,
                "folder": "",
                "name": "default",
                "options": {
                  "path": "/var/lib/grafana/dashboards/default"
                },
                "orgId": 1,
                "type": "file"
              }
            ]
          }
        },
        "dashboards": {
          "default": {
            "ceph-cluster": {
              "datasource": [
                {
                  "name": "DS_PROMETHEUS",
                  "value": "prometheus"
                }
              ],
              "gnetId": 2842,
              "revision": 18
            },
            "ceph-osd": {
              "datasource": [
                {
                  "name": "DS_PROMETHEUS",
                  "value": "prometheus"
                }
              ],
              "gnetId": 5336,
              "revision": 9
            },
            "ceph-pools": {
              "datasource": [
                {
                  "name": "DS_PROMETHEUS",
                  "value": "prometheus"
                }
              ],
              "gnetId": 5342,
              "revision": 9
            },
            "cert-manager": {
              "gnetId": 20842,
              "revision": 3
            },
            "cilium-agent": {
              "datasource": [
                {
                  "name": "DS_PROMETHEUS",
                  "value": "prometheus"
                }
              ],
              "url": "https://raw.githubusercontent.com/cilium/cilium/v1.20.4/install/kubernetes/cilium/files/cilium-agent/dashboards/cilium-dashboard.json"
            },
            "cilium-operator": {
              "datasource": [
                {
                  "name": "DS_PROMETHEUS",
                  "value": "prometheus"
                }
              ],
              "url": "https://raw.githubusercontent.com/cilium/cilium/v1.20.4/install/kubernetes/cilium/files/cilium-operator/dashboards/cilium-operator-dashboard.json"
            },
            "kernel-events": {
              "json": "{\n  \"title\": \"Kernel logs and Kubernetes events\",\n  \"uid\": \"spx-kernel-events\",\n  \"schemaVersion\": 39,\n  \"editable\": true,\n  \"time\": {\"from\": \"now-6h\", \"to\": \"now\"},\n  \"refresh\": \"1m\",\n  \"templating\": {\"list\": [\n    {\"name\": \"datasource\", \"type\": \"datasource\", \"query\": \"loki\", \"label\": \"Datasource\"},\n    {\"name\": \"node\", \"type\": \"query\", \"label\": \"Node\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"refresh\": 2, \"includeAll\": true, \"allValue\": \".+\", \"multi\": true, \"current\": {\"text\": \"All\", \"value\": \"$__all\"}, \"query\": {\"refId\": \"node\", \"type\": 1, \"label\": \"node_name\", \"stream\": \"{job=\\\"kernel\\\"}\"}},\n    {\"name\": \"level\", \"type\": \"custom\", \"label\": \"Kernel level\", \"query\": \"emerg,alert,crit,err,warning,notice,info,debug\", \"multi\": true, \"includeAll\": true, \"current\": {\"text\": [\"emerg\", \"alert\", \"crit\", \"err\", \"warning\"], \"value\": [\"emerg\", \"alert\", \"crit\", \"err\", \"warning\"]}},\n    {\"name\": \"type\", \"type\": \"custom\", \"label\": \"Event type\", \"query\": \"Warning,Normal\", \"multi\": true, \"includeAll\": true, \"current\": {\"text\": [\"Warning\"], \"value\": [\"Warning\"]}}\n  ]},\n  \"panels\": [\n    {\"id\": 1, \"type\": \"timeseries\", \"title\": \"Kernel errors by node\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"gridPos\": {\"h\": 8, \"w\": 12, \"x\": 0, \"y\": 0}, \"fieldConfig\": {\"defaults\": {\"custom\": {\"drawStyle\": \"bars\", \"fillOpacity\": 80, \"stacking\": {\"mode\": \"normal\"}}, \"decimals\": 0, \"min\": 0}, \"overrides\": []}, \"targets\": [{\"refId\": \"A\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"queryType\": \"range\", \"expr\": \"sum by (node_name) (count_over_time({job=\\\"kernel\\\", node_name=~\\\"$node\\\", level=~\\\"emerg|alert|crit|err\\\"}[$__auto]))\"}]},\n    {\"id\": 2, \"type\": \"timeseries\", \"title\": \"Warning events by namespace\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"gridPos\": {\"h\": 8, \"w\": 12, \"x\": 12, \"y\": 0}, \"fieldConfig\": {\"defaults\": {\"custom\": {\"drawStyle\": \"bars\", \"fillOpacity\": 80, \"stacking\": {\"mode\": \"normal\"}}, \"decimals\": 0, \"min\": 0}, \"overrides\": []}, \"targets\": [{\"refId\": \"A\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"queryType\": \"range\", \"expr\": \"sum by (namespace) (count_over_time({job=\\\"kubernetes-events\\\", type=\\\"Warning\\\"}[$__auto]))\"}]},\n    {\"id\": 3, \"type\": \"logs\", \"title\": \"Kernel logs\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"gridPos\": {\"h\": 12, \"w\": 24, \"x\": 0, \"y\": 8}, \"options\": {\"showTime\": true, \"showLabels\": false, \"wrapLogMessage\": true, \"sortOrder\": \"Descending\", \"enableLogDetails\": true}, \"targets\": [{\"refId\": \"A\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"queryType\": \"range\", \"expr\": \"{job=\\\"kernel\\\", node_name=~\\\"$node\\\", level=~\\\"$level\\\"}\"}]},\n    {\"id\": 4, \"type\": \"logs\", \"title\": \"Kubernetes events\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"gridPos\": {\"h\": 12, \"w\": 24, \"x\": 0, \"y\": 20}, \"options\": {\"showTime\": true, \"showLabels\": false, \"wrapLogMessage\": true, \"sortOrder\": \"Descending\", \"enableLogDetails\": true}, \"targets\": [{\"refId\": \"A\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"queryType\": \"range\", \"expr\": \"{job=\\\"kubernetes-events\\\", type=~\\\"$type\\\"} | json | line_format `{{ \"{{.namespace}} {{.kind}}/{{.name}} {{.reason}}: {{.msg}}\" }}`\"}]}\n  ]\n}\n"
            },
            "kubevirt-control-plane": {
              "url": "https://raw.githubusercontent.com/kubevirt/monitoring/8e5747515aa4584e6cb7a83701798a55b7db2e1c/dashboards/grafana/kubevirt-control-plane.json"
            },
            "kubevirt-vm": {
              "datasource": [
                {
                  "name": "DS_PROMETHEUS",
                  "value": "prometheus"
                },
                {
                  "name": "VAR_DEFAULT_CPU_FREQUENCY_MEGA_HERTZ",
                  "value": "3000"
                }
              ],
              "gnetId": 25834,
              "revision": 1
            },
            "velero": {
              "gnetId": 16829,
              "revision": 5
            }
          }
        },
        "defaultCurlOptions": "-sf",
        "ingress": {
          "annotations": {
            "cert-manager.io/cluster-issuer": "letsencrypt"
          },
          "enabled": true,
          "hosts": [
            "invalid"
          ],
          "tls": [
            {
              "hosts": [
                "invalid"
              ],
              "secretName": "grafana-tls"
            }
          ]
        },
        "sidecar": {
          "dashboards": {
            "enabled": true,
            "searchNamespace": "ALL"
          }
        }
      },
      "kubeControllerManager": {
        "service": {
          "selector": {
            "k8s-app": "kube-controller-manager"
          }
        }
      },
      "kubeEtcd": {
        "service": {
          "selector": {
            "k8s-app": "kube-controller-manager"
          }
        },
        "serviceMonitor": {
          "metricRelabelings": [
            {
              "action": "labeldrop",
              "regex": "pod"
            }
          ],
          "relabelings": [
            {
              "action": "replace",
              "regex": "^(.*)$",
              "replacement": "$1",
              "separator": ";",
              "sourceLabels": [
                "__meta_kubernetes_pod_node_name"
              ],
              "targetLabel": "nodename"
            }
          ]
        }
      },
      "kubeScheduler": {
        "service": {
          "selector": {
            "k8s-app": "kube-scheduler"
          }
        }
      },
      "prometheus": {
        "prometheusSpec": {
          "podMonitorSelectorNilUsesHelmValues": false,
          "retention": "30d",
          "retentionSize": "45GB",
          "serviceMonitorSelectorNilUsesHelmValues": false,
          "storageSpec": {
            "volumeClaimTemplate": {
              "spec": {
                "resources": {
                  "requests": {
                    "storage": "50Gi"
                  }
                }
              }
            }
          }
        }
      }
    },
    "wave": "100"
  },
  "promtail": {
    "automation": {
      "cleanupOnDeletion": true,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": false,
    "helm": {
      "chart": "promtail",
      "releaseName": "promtail"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "promtail-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "https://grafana.github.io/helm-charts",
    "targetRevision": "6.17.1",
    "values": {
      "config": {
        "clients": [
          {
            "tenant_id": 1,
            "url": "http://loki.loki-system:3100/loki/api/v1/push"
          }
        ]
      },
      "serviceMonitor": {
        "enabled": true
      }
    },
    "wave": "100"
  },
  "rook-connection": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": [
        "RespectIgnoreDifferences=true"
      ]
    },
    "enabled": true,
    "helm": {
      "chart": "spx-rook-connection",
      "releaseName": "spx-rook-connection"
    },
    "ignoreDifferences": [
      {
        "jsonPointers": [
          "/data/data",
          "/data/mapping"
        ],
        "kind": "ConfigMap"
      }
    ],
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "rook-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "path": ".",
    "repoURL": "oci://ghcr.io/super-phenix/charts/spx-rook-connection",
    "targetRevision": "",
    "values": {
      "clusters": [
        {
          "blockPools": [
            {
              "name": "spx-rbd-3x",
              "storageClasses": [
                {
                  "default": true,
                  "fs": "ext4",
                  "name": "spx-rbd-3x"
                }
              ]
            }
          ],
          "clusterID": "spx-storage",
          "csi": {
            "rbdNodeSecretName": "rook-csi-rbd-node",
            "rbdProvisionerSecretName": "rook-csi-rbd-provisioner",
            "secretNamespace": "spx-storage"
          },
          "enabled": "{{ eq $.Values.cluster.deploymentTopology \"Hyperconverged\" }}",
          "local": true,
          "name": "spx-storage"
        }
      ]
    },
    "wave": "0"
  },
  "rook-local-cluster": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "rook-ceph-cluster",
      "releaseName": "rook-local-cluster"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage"
    ],
    "namespace": "spx-storage",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "https://charts.rook.io/release",
    "targetRevision": "1.18.11",
    "values": {
      "cephBlockPools": [
        {
          "name": "spx-rbd-3x",
          "spec": {
            "enableCrushUpdates": true,
            "enableRBDStats": true,
            "failureDomain": "host",
            "replicated": {
              "size": 3
            }
          },
          "storageClass": {
            "allowVolumeExpansion": true,
            "enabled": "{{- eq (include \"superphenix-system.effectiveMode\" $) \"DecoupledStorage\" | ternary \"true\" \"\" -}}",
            "isDefault": true,
            "mountOptions": [
              "discard"
            ],
            "name": "spx-storage.spx-rbd-3x",
            "parameters": {
              "csi.storage.k8s.io/controller-expand-secret-name": "rook-csi-rbd-provisioner",
              "csi.storage.k8s.io/controller-expand-secret-namespace": "spx-storage",
              "csi.storage.k8s.io/controller-publish-secret-name": "rook-csi-rbd-provisioner",
              "csi.storage.k8s.io/controller-publish-secret-namespace": "spx-storage",
              "csi.storage.k8s.io/fstype": "ext4",
              "csi.storage.k8s.io/node-stage-secret-name": "rook-csi-rbd-node",
              "csi.storage.k8s.io/node-stage-secret-namespace": "spx-storage",
              "csi.storage.k8s.io/provisioner-secret-name": "rook-csi-rbd-provisioner",
              "csi.storage.k8s.io/provisioner-secret-namespace": "spx-storage",
              "imageFeatures": "layering,fast-diff,object-map,deep-flatten,exclusive-lock",
              "imageFormat": "2"
            },
            "reclaimPolicy": "Delete",
            "volumeBindingMode": "Immediate"
          }
        }
      ],
      "cephClusterSpec": {
        "cephConfig": {
          "global": {
            "rbd_mirroring_max_mirroring_snapshots": "30",
            "rbd_move_to_trash_on_remove": "true",
            "rbd_move_to_trash_on_remove_expire_seconds": "604800"
          }
        },
        "cephVersion": {
          "image": "quay.io/ceph/ceph:v19.2.4"
        },
        "crashCollector": {
          "daysToRetain": 30,
          "disable": false
        },
        "dashboard": {
          "enabled": true,
          "prometheusEndpoint": "http://prometheus-kube-prometheus-prometheus.prometheus-system:9090",
          "prometheusEndpointSSLVerify": false,
          "ssl": false
        },
        "network": {
          "ipFamily": "IPv4",
          "provider": "host"
        },
        "storage": {
          "useAllDevices": true
        }
      },
      "cephFileSystems": [],
      "cephObjectStores": [],
      "clusterName": "{{ $.Values.cluster.name }}",
      "ingress": {
        "dashboard": {
          "annotations": {
            "cert-manager.io/cluster-issuer": "letsencrypt"
          },
          "host": {
            "name": "ceph.example.org",
            "path": "/"
          },
          "tls": [
            {
              "hosts": [
                "ceph.example.org"
              ],
              "secretName": "ceph-dashboard-tls"
            }
          ]
        }
      },
      "monitoring": {
        "enabled": true
      },
      "operatorNamespace": "rook-system",
      "toolbox": {
        "enabled": true
      }
    },
    "wave": "0"
  },
  "rook-operator": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "rook-ceph",
      "releaseName": "rook-operator"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "rook-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "https://charts.rook.io/release",
    "targetRevision": "1.18.11",
    "values": {
      "csi": {
        "csiAddons": {
          "enabled": true
        },
        "enableCSIHostNetwork": true,
        "enableCephfsDriver": false,
        "enableOMAPGenerator": true,
        "rookUseCsiOperator": true,
        "serviceMonitor": {
          "enabled": true
        }
      },
      "discoveryDaemonInterval": "5m",
      "enableDiscoveryDaemon": "{{- has (include \"superphenix-system.effectiveMode\" $) (list \"Hyperconverged\" \"DecoupledStorage\") | ternary \"true\" \"false\" -}}",
      "enforceHostNetwork": true,
      "monitoring": {
        "enabled": true
      },
      "obcAllowAdditionalConfigFields": "maxObjects,maxSize,bucketMaxObjects,bucketMaxSize,bucketPolicy,bucketLifecycle",
      "useOperatorHostNetwork": true
    },
    "wave": "-5"
  },
  "snapscheduler": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "snapscheduler",
      "releaseName": "snapscheduler"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "snapscheduler-system",
    "repoURL": "https://backube.github.io/helm-charts/",
    "targetRevision": "3.5.0",
    "values": {
      "enableOwnerReferences": true,
      "replicaCount": 2
    },
    "wave": "0"
  },
  "superphenix-api": {
    "automation": {
      "enabled": true,
      "prune": true,
      "selfHeal": true
    },
    "enabled": true,
    "helm": {
      "chart": "superphenix-api",
      "releaseName": "superphenix-api"
    },
    "modes": [
      "Management"
    ],
    "repoURL": "oci://ghcr.io/super-phenix/charts/superphenix-api",
    "targetRevision": "",
    "values": {
      "config": {
        "argoCdUrl": "https://argocd.example.org",
        "argoController": {
          "appProjectNamespace": "{{ $.Release.Namespace }}"
        },
        "authentication": {
          "kratosEndpoint": "http://kratos-public.{{ $.Release.Namespace }}.svc.cluster.local"
        },
        "azs": {
          "local": {
            "authSecret": "secret!",
            "controllerUrl": "http://superphenix-controller.{{ (index $.Values.apps \"superphenix-controller\").namespace }}.svc.cluster.local:8080",
            "destination": "in-cluster",
            "name": "Local AZ"
          }
        },
        "database": {
          "database": "superphenix",
          "host": "postgres.{{ $.Release.Namespace }}.svc",
          "password": "{{ $.Values.apps.postgres.values.auth.password }}",
          "port": 5432,
          "username": "superphenix"
        },
        "permify": {
          "url": "permify.{{ $.Release.Namespace }}.svc:3478"
        },
        "productsConfig": {
          "argoApp": {
            "dbaas": {
              "versions": {}
            },
            "kubernetes": {
              "azDomains": {
                "local": {
                  "external": "%s.{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
                  "internal": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
                }
              },
              "versions": {
                "0.0.0": {
                  "kubeVersions": [
                    {
                      "version": "v1.37.4"
                    },
                    {
                      "version": "v1.36.3"
                    },
                    {
                      "version": "v1.35.5"
                    }
                  ],
                  "repo": {
                    "chart": "sfs-kaas",
                    "repoURL": "ghcr.io/super-phenix/charts",
                    "targetRevision": "0.0.0"
                  }
                },
                "0.10.0": {
                  "kubeVersions": [
                    {
                      "version": "v1.36.3"
                    },
                    {
                      "version": "v1.35.5"
                    }
                  ],
                  "repo": {
                    "chart": "sfs-kaas",
                    "repoURL": "ghcr.io/super-phenix/charts",
                    "targetRevision": "0.10.0"
                  }
                },
                "0.11.0": {
                  "kubeVersions": [
                    {
                      "version": "v1.37.4"
                    },
                    {
                      "version": "v1.36.3"
                    },
                    {
                      "version": "v1.35.5"
                    }
                  ],
                  "repo": {
                    "chart": "sfs-kaas",
                    "repoURL": "ghcr.io/super-phenix/charts",
                    "targetRevision": "0.11.0"
                  }
                }
              }
            }
          }
        },
        "session": {
          "cookies": {
            "domain": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
          },
          "cors": {
            "allowedOrigins": [
              "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
            ]
          },
          "defaultReturnUrl": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/callback"
        },
        "swagger": {
          "baseURL": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
        },
        "userSettings": {
          "enableProjectDefaultResources": true,
          "userIsActiveOnCreate": true
        }
      },
      "ingress": {
        "annotations": {
          "nginx.ingress.kubernetes.io/rewrite-target": "/$2"
        },
        "enabled": true,
        "hosts": [
          {
            "host": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
            "paths": [
              {
                "path": "/api(/|$)(.*)"
              }
            ]
          }
        ],
        "tls": [
          {
            "hosts": [
              "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
            ],
            "secretName": "superphenix-api-tls"
          }
        ]
      }
    }
  },
  "superphenix-console": {
    "automation": {
      "enabled": true,
      "prune": true,
      "selfHeal": true
    },
    "enabled": true,
    "helm": {
      "chart": "superphenix-console",
      "releaseName": "superphenix-console"
    },
    "modes": [
      "Management"
    ],
    "repoURL": "oci://ghcr.io/super-phenix/charts/superphenix-console",
    "targetRevision": "0.8.0",
    "values": {
      "config": {
        "apiUrl": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}/api",
        "authUrl": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/accounts"
      },
      "domain": "console.example.org",
      "ingress": {
        "enabled": true,
        "hosts": [
          {
            "host": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
            "paths": [
              {
                "path": "/"
              }
            ]
          }
        ],
        "tls": [
          {
            "hosts": [
              "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
            ],
            "secretName": "superphenix-console-tls"
          }
        ]
      }
    }
  },
  "superphenix-controller": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": [
        "SkipDryRunOnMissingResource=true"
      ]
    },
    "enabled": true,
    "helm": {
      "chart": "superphenix-controller",
      "releaseName": "superphenix-controller"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "superphenix-system",
    "repoURL": "ghcr.io/super-phenix/charts",
    "targetRevision": "",
    "values": {
      "config": {
        "containerDiskCatalog": {
          "windows-virtio-drivers": {
            "bus": "sata",
            "displayName": "Windows VirtIO Driver",
            "image": "quay.io/kubevirt/virtio-container-disk:v1.7.0",
            "recommended": true,
            "supportedOS": [
              "windows"
            ]
          }
        },
        "http": {
          "authSecret": "secret!"
        },
        "productsConfig": {
          "blockStorage": {
            "storageClassMapping": {
              "default": "spx-storage.spx-rbd-3x"
            }
          },
          "eipDefault": {
            "externalSubnet": "external-subnet"
          },
          "natGatewayDefault": {
            "bgpSpeaker": {
              "enabled": false
            },
            "defaultRoutes": [
              {
                "cidr": "198.18.0.0/16",
                "nextHopIP": "gateway"
              }
            ],
            "externalSubnets": [
              "external-subnet"
            ]
          }
        }
      }
    },
    "wave": "10"
  },
  "talos-backup": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": false,
    "helm": {
      "chart": "talos-backup",
      "releaseName": "talos-backup"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "talos-backup",
    "repoURL": "oci://ghcr.io/super-phenix/charts/talos-backup",
    "targetRevision": "0.1.0"
  },
  "talos-operator": {
    "automation": {
      "enabled": true,
      "prune": true,
      "selfHeal": true
    },
    "enabled": false,
    "helm": {
      "chart": "talos-operator",
      "releaseName": "talos-operator"
    },
    "modes": [
      "Management"
    ],
    "repoURL": "https://alperencelik.github.io/helm-charts",
    "targetRevision": "0.6.1",
    "values": {
      "featureFlags": {
        "enablePxeBootStack": true
      }
    }
  },
  "traefik": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "traefik",
      "releaseName": "traefik"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload",
      "DecoupledStorage"
    ],
    "namespace": "traefik-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "https://traefik.github.io/charts",
    "targetRevision": "41.0.1",
    "values": {
      "accessLog": {
        "enabled": true
      },
      "api": {
        "dashboard": false
      },
      "deployment": {
        "enabled": true,
        "kind": "DaemonSet",
        "terminationGracePeriodSeconds": 240
      },
      "extraObjects": [
        "apiVersion: cert-manager.io/v1\nkind: Certificate\nmetadata:\n  name: superphenix-self-signed\nspec:\n  commonName: superphenix-self-signed\n  secretName: superphenix-self-signed\n  duration: 168h\n  renewBefore: 24h\n  issuerRef:\n    name: selfsigned\n    kind: ClusterIssuer\n"
      ],
      "gateway": {
        "enabled": false
      },
      "gatewayClass": {
        "enabled": true,
        "name": "traefik"
      },
      "global": {
        "checkNewVersion": false
      },
      "hostNetwork": true,
      "ingressClass": {
        "enabled": true
      },
      "metrics": {
        "prometheus": {
          "serviceMonitor": {
            "enabled": false
          }
        }
      },
      "podSecurityContext": {
        "runAsGroup": 0,
        "runAsNonRoot": false,
        "runAsUser": 0
      },
      "ports": {
        "kaas-api-tls": {
          "expose": {
            "default": true
          },
          "exposedPort": 7444,
          "http": {
            "tls": {
              "enabled": true
            }
          },
          "port": 7444,
          "protocol": "TCP"
        },
        "kaas-https": {
          "expose": {
            "default": true
          },
          "exposedPort": 7443,
          "http": {
            "tls": {
              "enabled": true
            }
          },
          "port": 7443,
          "protocol": "TCP"
        },
        "kaas-konnectivity": {
          "expose": {
            "default": true
          },
          "exposedPort": 7442,
          "http": {
            "tls": {
              "enabled": true
            }
          },
          "port": 7442,
          "protocol": "TCP"
        },
        "metrics": {
          "exposedPort": 9101,
          "port": 9101
        },
        "web": {
          "port": 80
        },
        "websecure": {
          "port": 443,
          "transport": {
            "lifeCycle": {
              "graceTimeOut": "3m"
            },
            "respondingTimeouts": {
              "readTimeout": "1h"
            }
          }
        }
      },
      "providers": {
        "kubernetesGateway": {
          "enabled": true
        },
        "kubernetesIngressNGINX": {
          "enabled": true,
          "proxyBodySize": 104857600,
          "proxyReadTimeout": 36000,
          "proxySendTimeout": 36000,
          "watchIngressWithoutClass": true
        }
      },
      "securityContext": {
        "capabilities": {
          "add": [
            "NET_BIND_SERVICE"
          ],
          "drop": [
            "ALL"
          ]
        }
      },
      "service": {
        "type": "ClusterIP"
      },
      "tlsStore": {
        "default": {
          "defaultCertificate": {
            "secretName": "superphenix-self-signed"
          }
        }
      },
      "updateStrategy": {
        "rollingUpdate": {
          "maxSurge": 0,
          "maxUnavailable": 1
        },
        "type": "RollingUpdate"
      }
    },
    "wave": "0"
  },
  "tuned": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": false,
    "helm": {
      "chart": "tuned",
      "releaseName": "tuned"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledStorage",
      "DecoupledWorkload"
    ],
    "namespace": "tuned-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "oci://ghcr.io/super-phenix/charts/tuned",
    "targetRevision": "0.1.0",
    "wave": "0"
  },
  "velero": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "velero",
      "releaseName": "velero"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "velero-system",
    "nsLabels": {
      "pod-security.kubernetes.io/enforce": "privileged"
    },
    "repoURL": "https://vmware-tanzu.github.io/helm-charts",
    "targetRevision": "12.2.4",
    "values": {
      "configuration": {
        "backupStorageLocation": [],
        "defaultItemOperationTimeout": "8h",
        "features": "EnableCSI",
        "namespace": "velero-system",
        "restoreResourcePriorities": "vpc.kubeovn.io,subnet.kubeovn.io,vpc-nat-gateway.kubeovn.io,iptables-eip.kubeovn.io,iptables-fip-rule.kubeovn.io,iptables-snat-rule.kubeovn.io,iptables-dnat-rule.kubeovn.io,switch-lb-rule.kubeovn.io,networkpolicy.networking.k8s.io,network-attachment-definition.k8s.cni.cncf.io,controllerrevision.apps,datauploads.velero.io,persistentvolume,persistentvolumeclaim,datavolume.cdi.kubevirt.io,secret,virtualmachine.kubevirt.io,cluster.cluster.x-k8s.io,kubevirtcluster.infrastructure.cluster.x-k8s.io,configmap,issuer.cert-manager.io,certificate.cert-manager.io,serviceaccount,role.rbac.authorization.k8s.io,rolebinding.rbac.authorization.k8s.io,clusterrole.rbac.authorization.k8s.io,clusterrolebinding.rbac.authorization.k8s.io,etcdmember.etcd-operator.cozystack.io,etcdcluster.etcd-operator.cozystack.io,etcdcluster.etcd.aenix.io,datastore.kamaji.clastix.io,gateway.gateway.networking.k8s.io,tlsroute.gateway.networking.k8s.io,deployment.apps,kamajicontrolplane.controlplane.cluster.x-k8s.io,kubeadmconfigtemplate.bootstrap.cluster.x-k8s.io,kubevirtmachinetemplate.infrastructure.cluster.x-k8s.io,kubeadmconfig.bootstrap.cluster.x-k8s.io,kubevirtmachine.infrastructure.cluster.x-k8s.io,machine.cluster.x-k8s.io,machineset.cluster.x-k8s.io,machinedeployment.cluster.x-k8s.io,mutatingadmissionpolicy.admissionregistration.k8s.io,mutatingadmissionpolicybinding.admissionregistration.k8s.io"
      },
      "credentials": {
        "secretContents": {
          "cloud": ""
        }
      },
      "deployNodeAgent": true,
      "extraObjects": [
        {
          "apiVersion": "v1",
          "data": {
            "node-agent-config.json": "{\n    \"loadConcurrency\": {\n        \"globalConfig\": 40\n    }\n}\n"
          },
          "kind": "ConfigMap",
          "metadata": {
            "name": "node-agent-config",
            "namespace": "velero-system"
          }
        }
      ],
      "initContainers": [
        {
          "image": "velero/velero-plugin-for-aws:v1.12.1",
          "imagePullPolicy": "IfNotPresent",
          "name": "velero-plugin-for-aws",
          "volumeMounts": [
            {
              "mountPath": "/target",
              "name": "plugins"
            }
          ]
        },
        {
          "image": "quay.io/kubevirt/kubevirt-velero-plugin:v0.8.0",
          "imagePullPolicy": "IfNotPresent",
          "name": "velero-plugin-for-kubevirt",
          "volumeMounts": [
            {
              "mountPath": "/target",
              "name": "plugins"
            }
          ]
        },
        {
          "image": "ghcr.io/super-phenix/superphenix-velero-plugin:v0.1.0",
          "imagePullPolicy": "IfNotPresent",
          "name": "velero-plugin-for-superphenix",
          "volumeMounts": [
            {
              "mountPath": "/target",
              "name": "plugins"
            }
          ]
        }
      ],
      "metrics": {
        "serviceMonitor": {
          "enabled": true
        }
      },
      "nodeAgent": {
        "extraArgs": [
          "--node-agent-configmap=node-agent-config"
        ]
      },
      "snapshotsEnabled": false
    },
    "wave": "0"
  },
  "volume-replicator": {
    "automation": {
      "cleanupOnDeletion": false,
      "enabled": true,
      "prune": true,
      "selfHeal": true,
      "syncOptions": {}
    },
    "enabled": true,
    "helm": {
      "chart": "volume-replicator",
      "releaseName": "volume-replicator"
    },
    "modes": [
      "Hyperconverged",
      "DecoupledWorkload"
    ],
    "namespace": "volume-replicator",
    "repoURL": "ghcr.io/super-phenix/helm-charts",
    "targetRevision": "0.5.1",
    "values": {
      "exclusionRegex": "^prime-.*$|^tmp-.*$"
    }
  }
}
</pre>
</td>
			<td>Per-application settings. Each key defines an Argo CD Application that is generated conditionally based on `enabled` and `modes` (see the README).</td>
		</tr>
		<tr>
			<td>apps.alloy</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": false,
  "helm": {
    "chart": "alloy",
    "releaseName": "alloy"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "alloy-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "https://grafana.github.io/helm-charts",
  "targetRevision": "1.17.0",
  "values": {
    "alloy": {
      "clustering": {
        "enabled": true
      },
      "configMap": {
        "content": "loki.write \"default\" {\n  endpoint {\n    url       = \"http://loki.loki-system:3100/loki/api/v1/push\"\n    tenant_id = \"1\"\n    // Never drop logs while Loki is down (default is 10 retries), and retry often enough\n    // to flush the queue within the 15s Alloy has to drain it when it stops.\n    max_backoff_retries = 0\n    max_backoff_period  = \"10s\"\n  }\n}\n\n// Kernel logs, formatted by Talos as \"\u003cfacility\u003e: \u003clevel\u003e: [\u003ctimestamp\u003e]: \u003cmessage\u003e\"\nlocal.file_match \"kernel\" {\n  path_targets = [{\n    __path__  = \"/var/log/kernel.log\",\n    job       = \"kernel\",\n    node_name = sys.env(\"HOSTNAME\"),\n  }]\n}\n\nloki.source.file \"kernel\" {\n  targets    = local.file_match.kernel.targets\n  forward_to = [loki.process.kernel.receiver]\n}\n\nloki.process \"kernel\" {\n  stage.regex {\n    expression = `^(?P\u003cfacility\u003e\\S+):\\s+(?P\u003clevel\u003e\\S+): \\[(?P\u003cts\u003e[^\\]]+)\\]: (?P\u003cmsg\u003e.*)$`\n  }\n  stage.labels {\n    values = { facility = \"\", level = \"\" }\n  }\n  stage.timestamp {\n    source = \"ts\"\n    format = \"RFC3339Nano\"\n  }\n  stage.output {\n    source = \"msg\"\n  }\n  forward_to = [loki.write.default.receiver]\n}\n\n// Container logs, with the same labels as the ones set by Promtail\ndiscovery.kubernetes \"pods\" {\n  role = \"pod\"\n  selectors {\n    role  = \"pod\"\n    field = \"spec.nodeName=\" + sys.env(\"HOSTNAME\")\n  }\n}\n\ndiscovery.relabel \"pods\" {\n  targets = discovery.kubernetes.pods.targets\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_controller_name\"]\n    regex         = `([0-9a-z-.]+?)(-[0-9a-f]{8,10})?`\n    target_label  = \"__tmp_controller_name\"\n  }\n  rule {\n    source_labels = [\n      \"__meta_kubernetes_pod_label_app_kubernetes_io_name\",\n      \"__meta_kubernetes_pod_label_app\",\n      \"__tmp_controller_name\",\n      \"__meta_kubernetes_pod_name\",\n    ]\n    regex        = `^;*([^;]+)(;.*)?$`\n    target_label = \"app\"\n  }\n  rule {\n    source_labels = [\n      \"__meta_kubernetes_pod_label_app_kubernetes_io_instance\",\n      \"__meta_kubernetes_pod_label_instance\",\n    ]\n    regex        = `^;*([^;]+)(;.*)?$`\n    target_label = \"instance\"\n  }\n  rule {\n    source_labels = [\n      \"__meta_kubernetes_pod_label_app_kubernetes_io_component\",\n      \"__meta_kubernetes_pod_label_component\",\n    ]\n    regex        = `^;*([^;]+)(;.*)?$`\n    target_label = \"component\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_node_name\"]\n    target_label  = \"node_name\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_namespace\"]\n    target_label  = \"namespace\"\n  }\n  rule {\n    source_labels = [\"namespace\", \"app\"]\n    separator     = \"/\"\n    target_label  = \"job\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_name\"]\n    target_label  = \"pod\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_container_name\"]\n    target_label  = \"container\"\n  }\n  rule {\n    source_labels = [\"__meta_kubernetes_pod_uid\", \"__meta_kubernetes_pod_container_name\"]\n    separator     = \"/\"\n    replacement   = \"/var/log/pods/*$1/*.log\"\n    target_label  = \"__path__\"\n  }\n  // The log directory of static pods is named after their config hash\n  rule {\n    source_labels = [\n      \"__meta_kubernetes_pod_annotationpresent_kubernetes_io_config_hash\",\n      \"__meta_kubernetes_pod_annotation_kubernetes_io_config_hash\",\n      \"__meta_kubernetes_pod_container_name\",\n    ]\n    separator    = \"/\"\n    regex        = \"true/(.*)\"\n    replacement  = \"/var/log/pods/*$1/*.log\"\n    target_label = \"__path__\"\n  }\n}\n\nlocal.file_match \"pods\" {\n  path_targets = discovery.relabel.pods.output\n}\n\nloki.source.file \"pods\" {\n  targets    = local.file_match.pods.targets\n  forward_to = [loki.process.pods.receiver]\n}\n\nloki.process \"pods\" {\n  stage.cri {}\n  forward_to = [loki.write.default.receiver]\n}\n\n// Kubernetes events, so they outlive the 1h retention of the API server.\n// Without clustering, every node would send its own copy.\nloki.source.kubernetes_events \"cluster\" {\n  job_name   = \"kubernetes-events\"\n  log_format = \"json\"\n  clustering {\n    enabled = true\n  }\n  forward_to = [loki.process.events.receiver]\n}\n\nloki.process \"events\" {\n  stage.json {\n    expressions = { type = \"\" }\n  }\n  stage.labels {\n    values = { type = \"\" }\n  }\n  forward_to = [loki.write.default.receiver]\n}\n"
      },
      "enableReporting": false,
      "mounts": {
        "extra": [
          {
            "mountPath": "/var/lib/alloy",
            "name": "storage"
          }
        ],
        "varlog": true
      },
      "securityContext": {
        "allowPrivilegeEscalation": false,
        "capabilities": {
          "drop": [
            "ALL"
          ]
        },
        "readOnlyRootFilesystem": true,
        "runAsGroup": 0,
        "runAsUser": 0
      },
      "storagePath": "/var/lib/alloy"
    },
    "controller": {
      "tolerations": [
        {
          "operator": "Exists"
        }
      ],
      "type": "daemonset",
      "volumes": {
        "extra": [
          {
            "hostPath": {
              "path": "/var/lib/alloy",
              "type": "DirectoryOrCreate"
            },
            "name": "storage"
          }
        ]
      }
    },
    "crds": {
      "create": false
    },
    "rbac": {
      "clusterRules": [
        {
          "nonResourceURLs": [
            "/metrics"
          ],
          "verbs": [
            "get"
          ]
        }
      ],
      "rules": [
        {
          "apiGroups": [
            ""
          ],
          "resources": [
            "pods",
            "events"
          ],
          "verbs": [
            "get",
            "list",
            "watch"
          ]
        }
      ]
    },
    "serviceMonitor": {
      "enabled": true
    }
  },
  "wave": "100"
}
</pre>
</td>
			<td>Alloy: node-local agent that ships container logs, kernel logs and Kubernetes events to Loki. Kernel logs are read from /var/log/kernel.log, which Talos writes since v1.12.</td>
		</tr>
		<tr>
			<td>apps.cdi</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "cdi",
    "releaseName": "cdi"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "cdi-system",
  "repoURL": "oci://ghcr.io/super-phenix/charts/cdi",
  "targetRevision": "0.1.0",
  "wave": "5"
}
</pre>
</td>
			<td>Containerized Data Importer (CDI) for KubeVirt. Provisions VM disks from images, PVCs or uploads.</td>
		</tr>
		<tr>
			<td>apps.ceph-csi-drivers</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": false,
  "helm": {
    "chart": "ceph-csi-drivers",
    "releaseName": "ceph-csi-drivers"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "rook-system",
  "repoURL": "https://ceph.github.io/ceph-csi-operator",
  "targetRevision": "1.1.0",
  "values": {
    "drivers": {
      "cephfs": {
        "enabled": false
      },
      "nfs": {
        "enabled": false
      },
      "nvmeof": {
        "enabled": false
      },
      "rbd": {
        "controllerPlugin": {
          "hostNetwork": true,
          "priorityClassName": "system-cluster-critical"
        },
        "deployCsiAddons": true,
        "enabled": true,
        "generateOMapInfo": true,
        "imageSet": {
          "name": "rook-csi-operator-image-set-configmap"
        },
        "name": "rook-system.rbd.csi.ceph.com",
        "nodePlugin": {
          "priorityClassName": "system-node-critical"
        }
      }
    },
    "operatorConfig": {
      "namespace": "rook-system"
    }
  },
  "wave": "-4"
}
</pre>
</td>
			<td>The Ceph CSI driver, used to consume Ceph storage. Do NOT enable this while `rook-operator` is still reconciling its own Driver/OperatorConfig CRs, or the two controllers will fight over the same objects. The driver name below is kept identical to what Rook generates today (`<operator-namespace>.rbd.csi.ceph.com`), so existing StorageClasses, the VolumeReplicationClass and PVs are unaffected if this is ever enabled in Rook's place.  Known gaps versus `rook-operator.values.csi` (this chart has no equivalent setting):   - `csiAddonsRBDProvisionerPort: 9071`, our workaround for the host-network port clash.   - `serviceMonitor.enabled` (CSI metrics ServiceMonitor) has no counterpart here.   - `enableCSIHostNetwork`: the `Driver` CR only exposes `hostNetwork` on the     controller plugin (set below); the node plugin DaemonSets have no equivalent field     in this chart and always run on the pod network.</td>
		</tr>
		<tr>
			<td>apps.cert-manager</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "cert-manager",
    "releaseName": "cert-manager"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "cert-manager-system",
  "repoURL": "https://charts.jetstack.io",
  "targetRevision": "1.21.3",
  "values": {
    "crds": {
      "enabled": true
    },
    "enableCertificateOwnerRef": true,
    "extraObjects": [
      "apiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata:\n  name: letsencrypt\nspec:\n  acme:\n    # The ACME server URL\n    server: https://acme-v02.api.letsencrypt.org/directory\n\n    # Name of a secret used to store the ACME account private key\n    privateKeySecretRef:\n      name: letsencrypt\n\n    # Enable the HTTP-01 challenge provider\n    solvers:\n    - http01:\n        ingress: {}\n",
      "apiVersion: cert-manager.io/v1\nkind: ClusterIssuer\nmetadata:\n  name: selfsigned\nspec:\n  selfSigned: {}\n"
    ],
    "prometheus": {
      "servicemonitor": {
        "enabled": true
      }
    }
  },
  "wave": "-10"
}
</pre>
</td>
			<td>cert-manager: issues and renews TLS certificates, including via Let's Encrypt ACME.</td>
		</tr>
		<tr>
			<td>apps.cilium</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "cilium",
    "releaseName": "cilium"
  },
  "modes": [
    "DecoupledStorage"
  ],
  "namespace": "kube-system",
  "repoURL": "https://helm.cilium.io/",
  "targetRevision": "1.20.4",
  "values": {
    "cgroup": {
      "autoMount": {
        "enabled": false
      },
      "hostRoot": "/sys/fs/cgroup"
    },
    "envoy": {
      "enabled": false
    },
    "hubble": {
      "enabled": false
    },
    "ipam": {
      "mode": "kubernetes"
    },
    "ipv4": {
      "enabled": true
    },
    "ipv6": {
      "enabled": true
    },
    "k8s": {
      "requireIPv4PodCIDR": true,
      "requireIPv6PodCIDR": true
    },
    "k8sServiceHost": "localhost",
    "k8sServicePort": 7445,
    "kubeProxyReplacement": true,
    "prometheus": {
      "enabled": true
    },
    "securityContext": {
      "capabilities": {
        "ciliumAgent": [
          "CHOWN",
          "KILL",
          "NET_ADMIN",
          "NET_RAW",
          "IPC_LOCK",
          "SYS_ADMIN",
          "SYS_RESOURCE",
          "DAC_OVERRIDE",
          "FOWNER",
          "SETGID",
          "SETUID"
        ],
        "cleanCiliumState": [
          "NET_ADMIN",
          "SYS_ADMIN",
          "SYS_RESOURCE"
        ]
      }
    }
  },
  "wave": "-100"
}
</pre>
</td>
			<td>Cilium CNI, used on storage clusters where the Kube-OVN overlay is not needed. TODO: Consider phasing Cilium out and using Kube-OVN everywhere.</td>
		</tr>
		<tr>
			<td>apps.cluster-api-operator</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "cluster-api-operator",
    "releaseName": "cluster-api-operator"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "capi-operator-system",
  "repoURL": "https://kubernetes-sigs.github.io/cluster-api-operator",
  "targetRevision": "0.29.0",
  "values": {
    "bootstrap": {
      "kubeadm": {
        "version": "v1.13.8"
      }
    },
    "controlPlane": {
      "kamaji": {
        "version": "v0.21.0"
      }
    },
    "core": {
      "cluster-api": {
        "version": "v1.13.8"
      }
    },
    "infrastructure": {
      "kubevirt": {
        "version": "v0.11.2"
      }
    }
  },
  "wave": "15"
}
</pre>
</td>
			<td>Cluster API operator: installs the providers used by the KaaS stack (core, bootstrap, infra, control-plane).</td>
		</tr>
		<tr>
			<td>apps.cnpg</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": false,
  "helm": {
    "chart": "cloudnative-pg",
    "releaseName": "cnpg"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "cnpg-system",
  "repoURL": "https://cloudnative-pg.github.io/charts",
  "targetRevision": "0.29.1",
  "wave": "5"
}
</pre>
</td>
			<td>CloudNative-PG: operator and CRDs backing the managed PostgreSQL product. Disabled by default.</td>
		</tr>
		<tr>
			<td>apps.coredns</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": [
      "SkipDryRunOnMissingResource=true"
    ]
  },
  "enabled": true,
  "helm": {
    "chart": "coredns",
    "releaseName": "coredns"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "coredns-system",
  "repoURL": "https://coredns.github.io/helm",
  "targetRevision": "1.50.4",
  "values": {
    "prometheus": {
      "monitor": {
        "enabled": true
      },
      "service": {
        "enabled": true
      }
    },
    "replicaCount": 2,
    "service": {
      "clusterIP": "fd00:100:ffff::a",
      "clusterIPs": [
        "fd00:100:ffff::a",
        "10.16.0.10"
      ],
      "ipFamilyPolicy": "RequireDualStack"
    }
  },
  "wave": "-100"
}
</pre>
</td>
			<td>CoreDNS used for DNS resolution within the Kubernetes clusters</td>
		</tr>
		<tr>
			<td>apps.csi-addons</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "csi-addons",
    "releaseName": "csi-addons"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload",
    "DecoupledStorage"
  ],
  "namespace": "csi-addons-system",
  "path": ".",
  "repoURL": "oci://ghcr.io/super-phenix/charts/csi-addons",
  "targetRevision": "0.14.0",
  "wave": "0"
}
</pre>
</td>
			<td>csi-addons: adds features such as volume replication and reclaim-space to the CSI drivers.</td>
		</tr>
		<tr>
			<td>apps.csi-snapshotter</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "external-snapshotter",
    "releaseName": "external-snapshotter"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload",
    "DecoupledStorage"
  ],
  "namespace": "csi-snapshotter-system",
  "path": ".",
  "repoURL": "oci://ghcr.io/super-phenix/charts/external-snapshotter",
  "targetRevision": "8.7.0",
  "wave": "0"
}
</pre>
</td>
			<td>external-snapshotter: adds VolumeSnapshot support to the CSI drivers.</td>
		</tr>
		<tr>
			<td>apps.etcd-operator</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "etcd-operator",
    "releaseName": "etcd-operator"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "etcd-operator-system",
  "repoURL": "ghcr.io/cozystack/charts",
  "targetRevision": "0.5.3",
  "values": {
    "etcdOperator": {
      "vpa": {
        "enabled": false
      }
    },
    "kubeRbacProxy": {
      "vpa": {
        "enabled": false
      }
    }
  },
  "wave": "5"
}
</pre>
</td>
			<td>etcd-operator: manages the etcd datastores backing Kamaji control planes.</td>
		</tr>
		<tr>
			<td>apps.gateway-api</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "directory": {
    "recurse": true
  },
  "enabled": true,
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload",
    "DecoupledStorage"
  ],
  "namespace": "kube-system",
  "path": "config/crd/standard",
  "repoURL": "https://github.com/kubernetes-sigs/gateway-api.git",
  "targetRevision": "v1.6.1",
  "wave": "0"
}
</pre>
</td>
			<td>Gateway API standard CRDs (installed cluster-wide).</td>
		</tr>
		<tr>
			<td>apps.idrac-exporter</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "enabled": true,
    "prune": true,
    "selfHeal": true
  },
  "enabled": false,
  "helm": {
    "chart": "idrac-exporter",
    "releaseName": "idrac-exporter",
    "values": {}
  },
  "modes": [
    "Management"
  ],
  "repoURL": "https://mrlhansen.github.io/idrac_exporter",
  "targetRevision": "2.6.1"
}
</pre>
</td>
			<td>iDRAC Exporter: Prometheus exporter for Dell iDRAC BMCs. Disabled by default.</td>
		</tr>
		<tr>
			<td>apps.kaas-controller</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "kaas-controller",
    "releaseName": "kaas-controller"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kaas-system",
  "repoURL": "ghcr.io/super-phenix/charts",
  "targetRevision": "",
  "wave": "15"
}
</pre>
</td>
			<td>KaaS controller: extra CRDs and controllers backing the Kubernetes-as-a-Service stack.</td>
		</tr>
		<tr>
			<td>apps.kaas-datastore</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "kaas-datastore",
    "releaseName": "kaas-datastore"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kaas-datastore-system",
  "repoURL": "ghcr.io/super-phenix/charts",
  "targetRevision": "",
  "values": {
    "dataStores": {
      "default": {
        "version": "3.6.7"
      }
    }
  },
  "wave": "5"
}
</pre>
</td>
			<td>KaaS datastore: provisions etcd clusters (via etcd-operator) used as Kamaji datastores.</td>
		</tr>
		<tr>
			<td>apps.kamaji</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "kamaji",
    "releaseName": "kamaji"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kamaji-system",
  "repoURL": "harbor.agoracalyce.net/spx-helm",
  "targetRevision": "26.9.30",
  "values": {
    "affinity": {
      "podAntiAffinity": {
        "preferredDuringSchedulingIgnoredDuringExecution": [
          {
            "podAffinityTerm": {
              "labelSelector": {
                "matchLabels": {
                  "app.kubernetes.io/name": "kamaji"
                }
              },
              "topologyKey": "kubernetes.io/hostname"
            },
            "weight": 1
          }
        ]
      }
    },
    "defaultDatastoreName": "default",
    "extraArgs": [
      "--certificate-expiration-deadline=336h"
    ],
    "image": {
      "tag": "26.9.5-edge"
    },
    "kamaji-etcd": {
      "deploy": false
    },
    "resources": {
      "limits": {
        "cpu": "1000m",
        "memory": "2Gi"
      },
      "requests": {
        "cpu": "100m",
        "memory": "200Mi"
      }
    }
  },
  "wave": "10"
}
</pre>
</td>
			<td>Kamaji: hosted Kubernetes control-plane provider used by the KaaS stack.</td>
		</tr>
		<tr>
			<td>apps.kratos</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "enabled": true,
    "prune": true,
    "selfHeal": true
  },
  "enabled": true,
  "helm": {
    "chart": "kratos",
    "releaseName": "kratos"
  },
  "modes": [
    "Management"
  ],
  "repoURL": "https://k8s.ory.sh/helm/charts",
  "targetRevision": "0.43.1",
  "values": {
    "globalSecret": "change-me-to-something-random-at-least-16-char-long",
    "ingress": {
      "public": {
        "annotations": {
          "nginx.ingress.kubernetes.io/rewrite-target": "/$2"
        },
        "enabled": true,
        "hosts": [
          {
            "host": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
            "paths": [
              {
                "path": "/accounts(/|$)(.*)",
                "pathType": "ImplementationSpecific"
              }
            ]
          }
        ],
        "tls": [
          {
            "hosts": [
              "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
            ],
            "secretName": "kratos-public-tls"
          }
        ]
      }
    },
    "kratos": {
      "automigration": {
        "enabled": true
      },
      "config": {
        "cookies": {
          "domain": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
          "same_site": "Strict"
        },
        "courier": {
          "smtp": {
            "connection_uri": "smtps://dummy@example.org:password@localhost:465/",
            "from_address": "superphenix@example.org",
            "from_name": "Superphenix Console"
          }
        },
        "dsn": "postgres://superphenix:{{ $.Values.apps.postgres.values.auth.password }}@postgres.{{ $.Release.Namespace }}.svc:5432/kratos?sslmode=disable",
        "identity": {
          "default_schema_id": "default",
          "schemas": [
            {
              "id": "default",
              "url": "file:///etc/config/identity.default.schema.json"
            }
          ]
        },
        "secrets": {
          "cipher": [
            "{{ printf \"%s-%s\" (index $.Values.apps \"kratos\").values.globalSecret \"cipher\" | sha256sum | trunc 32 }}"
          ],
          "cookie": [
            "{{ printf \"%s-%s\" (index $.Values.apps \"kratos\").values.globalSecret \"cookie\" | sha256sum | trunc 32 }}"
          ],
          "default": [
            "{{ printf \"%s-%s\" (index $.Values.apps \"kratos\").values.globalSecret \"default\" | sha256sum | trunc 32 }}"
          ]
        },
        "selfservice": {
          "allowed_return_urls": [
            "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/"
          ],
          "default_browser_return_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/",
          "flows": {
            "error": {
              "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/error"
            },
            "login": {
              "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/login"
            },
            "recovery": {
              "after": {
                "hooks": [
                  {
                    "hook": "revoke_active_sessions"
                  }
                ]
              },
              "enabled": true,
              "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/recovery"
            },
            "registration": {
              "after": {
                "code": {
                  "hooks": [
                    {
                      "hook": "show_verification_ui"
                    }
                  ]
                },
                "password": {
                  "hooks": [
                    {
                      "hook": "show_verification_ui"
                    }
                  ]
                },
                "webauthn": {
                  "hooks": [
                    {
                      "hook": "show_verification_ui"
                    }
                  ]
                }
              },
              "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/registration"
            },
            "settings": {
              "privileged_session_max_age": "15m",
              "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/settings"
            },
            "verification": {
              "enabled": false,
              "lifespan": "1h",
              "notify_unknown_recipients": false,
              "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/verification",
              "use": "code"
            }
          },
          "methods": {
            "code": {
              "config": {
                "lifespan": "15m"
              },
              "enabled": true
            }
          }
        },
        "serve": {
          "public": {
            "base_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/accounts",
            "cors": {
              "allow_credentials": true,
              "allowed_headers": [
                "Authorization",
                "Cookie",
                "Content-Type",
                "Max-Age",
                "X-Session-Token",
                "X-XSRF-TOKEN",
                "X-CSRF-TOKEN"
              ],
              "allowed_methods": [
                "POST",
                "GET",
                "PUT",
                "PATCH",
                "DELETE"
              ],
              "allowed_origins": [
                "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
              ],
              "enabled": true,
              "exposed_headers": [
                "Content-Type",
                "Set-Cookie"
              ]
            },
            "request_log": {
              "disable_for_health": true
            }
          }
        }
      },
      "identitySchemas": {
        "identity.default.schema.json": "{\n  \"$id\": \"https://schemas.ory.sh/presets/kratos/identity.email.schema.json\",\n  \"$schema\": \"http://json-schema.org/draft-07/schema#\",\n  \"title\": \"Person\",\n  \"type\": \"object\",\n  \"properties\": {\n    \"traits\": {\n      \"type\": \"object\",\n      \"properties\": {\n        \"email\": {\n          \"type\": \"string\",\n          \"format\": \"email\",\n          \"title\": \"Email\",\n          \"ory.sh/kratos\": {\n            \"credentials\": {\n              \"password\": {\n                \"identifier\": true\n              },\n              \"totp\": {\n                \"account_name\": true\n              },\n              \"webauthn\": {\n                \"identifier\": true\n              }\n            },\n            \"recovery\": {\n              \"via\": \"email\"\n            },\n            \"verification\": {\n              \"via\": \"email\"\n            }\n          }\n        },\n        \"name\": {\n          \"type\": \"object\",\n          \"properties\": {\n            \"first\": {\n              \"type\": \"string\",\n              \"title\": \"First name\"\n            },\n            \"last\": {\n              \"type\": \"string\",\n              \"title\": \"Last name\"\n            }\n          }\n        }\n      },\n      \"required\": [\"email\"],\n      \"additionalProperties\": false\n    }\n  }\n}\n"
      }
    },
    "secret": {
      "enableDefaultAnnotations": false,
      "extraAnnotations": {
        "argocd.argoproj.io/hook": "PreSync",
        "argocd.argoproj.io/sync-wave": "-10"
      }
    }
  }
}
</pre>
</td>
			<td>Ory Kratos: identity, session and self-service flows backing the Superphenix console.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.globalSecret</td>
			<td>string</td>
			<td><pre lang="json">
"change-me-to-something-random-at-least-16-char-long"
</pre>
</td>
			<td>Kratos global secret used to derive signing secrets. MUST be overridden per environment.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.automigration</td>
			<td>object</td>
			<td><pre lang="json">
{
  "enabled": true
}
</pre>
</td>
			<td>Run database migrations automatically on Kratos upgrades.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.cookies</td>
			<td>object</td>
			<td><pre lang="json">
{
  "domain": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
  "same_site": "Strict"
}
</pre>
</td>
			<td>Session cookie settings.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.courier</td>
			<td>object</td>
			<td><pre lang="json">
{
  "smtp": {
    "connection_uri": "smtps://dummy@example.org:password@localhost:465/",
    "from_address": "superphenix@example.org",
    "from_name": "Superphenix Console"
  }
}
</pre>
</td>
			<td>Mail server configuration to send verification/recovery emails. It must be specified, even if not in use.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.dsn</td>
			<td>string</td>
			<td><pre lang="json">
"postgres://superphenix:{{ $.Values.apps.postgres.values.auth.password }}@postgres.{{ $.Release.Namespace }}.svc:5432/kratos?sslmode=disable"
</pre>
</td>
			<td>Kratos DSN stores users, sessions, recovery codes and verification data.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.identity</td>
			<td>object</td>
			<td><pre lang="json">
{
  "default_schema_id": "default",
  "schemas": [
    {
      "id": "default",
      "url": "file:///etc/config/identity.default.schema.json"
    }
  ]
}
</pre>
</td>
			<td>Identity schemas used at registration.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.selfservice.allowed_return_urls</td>
			<td>list</td>
			<td><pre lang="json">
[
  "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/"
]
</pre>
</td>
			<td>Allowed post-flow redirect targets.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.selfservice.default_browser_return_url</td>
			<td>string</td>
			<td><pre lang="json">
"https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/"
</pre>
</td>
			<td>Default post-flow redirect target.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.selfservice.flows</td>
			<td>object</td>
			<td><pre lang="json">
{
  "error": {
    "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/error"
  },
  "login": {
    "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/login"
  },
  "recovery": {
    "after": {
      "hooks": [
        {
          "hook": "revoke_active_sessions"
        }
      ]
    },
    "enabled": true,
    "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/recovery"
  },
  "registration": {
    "after": {
      "code": {
        "hooks": [
          {
            "hook": "show_verification_ui"
          }
        ]
      },
      "password": {
        "hooks": [
          {
            "hook": "show_verification_ui"
          }
        ]
      },
      "webauthn": {
        "hooks": [
          {
            "hook": "show_verification_ui"
          }
        ]
      }
    },
    "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/registration"
  },
  "settings": {
    "privileged_session_max_age": "15m",
    "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/settings"
  },
  "verification": {
    "enabled": false,
    "lifespan": "1h",
    "notify_unknown_recipients": false,
    "ui_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/auth/verification",
    "use": "code"
  }
}
</pre>
</td>
			<td>Kratos self-service flow configuration (login, registration, recovery, ...).</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.selfservice.methods</td>
			<td>object</td>
			<td><pre lang="json">
{
  "code": {
    "config": {
      "lifespan": "15m"
    },
    "enabled": true
  }
}
</pre>
</td>
			<td>Enable code-based (one-time code) authentication.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.serve</td>
			<td>object</td>
			<td><pre lang="json">
{
  "public": {
    "base_url": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/accounts",
    "cors": {
      "allow_credentials": true,
      "allowed_headers": [
        "Authorization",
        "Cookie",
        "Content-Type",
        "Max-Age",
        "X-Session-Token",
        "X-XSRF-TOKEN",
        "X-CSRF-TOKEN"
      ],
      "allowed_methods": [
        "POST",
        "GET",
        "PUT",
        "PATCH",
        "DELETE"
      ],
      "allowed_origins": [
        "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
      ],
      "enabled": true,
      "exposed_headers": [
        "Content-Type",
        "Set-Cookie"
      ]
    },
    "request_log": {
      "disable_for_health": true
    }
  }
}
</pre>
</td>
			<td>Kratos public/admin listener configuration.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.config.serve.public.base_url</td>
			<td>string</td>
			<td><pre lang="json">
"https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/accounts"
</pre>
</td>
			<td>URL on which Kratos will listen, defaults to the same as the console The ingress adds a path prefix, that is not passed to Kratos. It is only used to avoid routing conflicts between the different elements of the console.</td>
		</tr>
		<tr>
			<td>apps.kratos.values.kratos.identitySchemas</td>
			<td>object</td>
			<td><pre lang="json">
{
  "identity.default.schema.json": "{\n  \"$id\": \"https://schemas.ory.sh/presets/kratos/identity.email.schema.json\",\n  \"$schema\": \"http://json-schema.org/draft-07/schema#\",\n  \"title\": \"Person\",\n  \"type\": \"object\",\n  \"properties\": {\n    \"traits\": {\n      \"type\": \"object\",\n      \"properties\": {\n        \"email\": {\n          \"type\": \"string\",\n          \"format\": \"email\",\n          \"title\": \"Email\",\n          \"ory.sh/kratos\": {\n            \"credentials\": {\n              \"password\": {\n                \"identifier\": true\n              },\n              \"totp\": {\n                \"account_name\": true\n              },\n              \"webauthn\": {\n                \"identifier\": true\n              }\n            },\n            \"recovery\": {\n              \"via\": \"email\"\n            },\n            \"verification\": {\n              \"via\": \"email\"\n            }\n          }\n        },\n        \"name\": {\n          \"type\": \"object\",\n          \"properties\": {\n            \"first\": {\n              \"type\": \"string\",\n              \"title\": \"First name\"\n            },\n            \"last\": {\n              \"type\": \"string\",\n              \"title\": \"Last name\"\n            }\n          }\n        }\n      },\n      \"required\": [\"email\"],\n      \"additionalProperties\": false\n    }\n  }\n}\n"
}
</pre>
</td>
			<td>Contents of the identity schema files referenced by `config.identity.schemas`.</td>
		</tr>
		<tr>
			<td>apps.kubeovn</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "kube-ovn-v2",
    "releaseName": "kube-ovn"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kube-system",
  "parameters": [
    {
      "name": "masterNodesLabels.kube-ovn/role",
      "value": "null"
    }
  ],
  "repoURL": "oci://ghcr.io/kubeovn/charts/kube-ovn-v2",
  "targetRevision": "v1.16.22",
  "values": {
    "apiNad": {
      "enabled": true
    },
    "extraObjects": [
      {
        "apiVersion": "kubeovn.io/v1",
        "kind": "Subnet",
        "metadata": {
          "name": "system-blackhole"
        },
        "spec": {
          "acls": [
            {
              "action": "drop",
              "direction": "from-lport",
              "match": "ip"
            },
            {
              "action": "drop",
              "direction": "to-lport",
              "match": "ip"
            }
          ],
          "cidrBlock": "fd00:666::/64",
          "disableGatewayCheck": true,
          "protocol": "IPv6",
          "provider": "system-blackhole.kube-system.ovn",
          "vpc": "system-blackhole-vpc"
        }
      },
      {
        "apiVersion": "kubeovn.io/v1",
        "kind": "Vpc",
        "metadata": {
          "name": "system-blackhole-vpc"
        },
        "spec": {}
      },
      {
        "apiVersion": "k8s.cni.cncf.io/v1",
        "kind": "NetworkAttachmentDefinition",
        "metadata": {
          "name": "system-blackhole",
          "namespace": "kube-system"
        },
        "spec": {
          "config": "{ \"cniVersion\": \"0.3.0\", \"type\": \"kube-ovn\", \"server_socket\": \"/run/openvswitch/kube-ovn-daemon.sock\", \"provider\": \"system-blackhole.kube-system.ovn\" }"
        }
      },
      {
        "apiVersion": "kubeovn.io/v1",
        "kind": "Subnet",
        "metadata": {
          "name": "system-isolated-egress"
        },
        "spec": {
          "allowEWTraffic": false,
          "cidrBlock": "10.32.0.0/16,fd00:110::/64",
          "gatewayType": "distributed",
          "mtu": 1380,
          "natOutgoing": true,
          "protocol": "Dual",
          "provider": "system-isolated-egress.kube-system.ovn",
          "vpc": "ovn-cluster"
        }
      },
      {
        "apiVersion": "k8s.cni.cncf.io/v1",
        "kind": "NetworkAttachmentDefinition",
        "metadata": {
          "name": "system-isolated-egress",
          "namespace": "kube-system"
        },
        "spec": {
          "config": "{ \"cniVersion\": \"0.3.0\", \"type\": \"kube-ovn\", \"server_socket\": \"/run/openvswitch/kube-ovn-daemon.sock\", \"provider\": \"system-isolated-egress.kube-system.ovn\" }"
        }
      },
      {
        "apiVersion": "kubeovn.io/v1",
        "kind": "Subnet",
        "metadata": {
          "name": "system-services"
        },
        "spec": {
          "cidrBlock": "fc00:100::/96",
          "gateway": "fc00:100::1",
          "protocol": "IPv6",
          "provider": "system-services.kube-system.ovn",
          "vpc": "ovn-cluster"
        }
      },
      {
        "apiVersion": "k8s.cni.cncf.io/v1",
        "kind": "NetworkAttachmentDefinition",
        "metadata": {
          "name": "system-services",
          "namespace": "kube-system"
        },
        "spec": {
          "config": "{ \"cniVersion\": \"0.3.0\", \"type\": \"kube-ovn\", \"server_socket\": \"/run/openvswitch/kube-ovn-daemon.sock\", \"provider\": \"system-services.kube-system.ovn\" }"
        }
      },
      {
        "apiVersion": "policy.networking.k8s.io/v1alpha2",
        "kind": "ClusterNetworkPolicy",
        "metadata": {
          "name": "system-network"
        },
        "spec": {
          "egress": [
            {
              "action": "Pass",
              "name": "system-services",
              "to": [
                {
                  "pods": {
                    "namespaceSelector": {},
                    "podSelector": {
                      "matchLabels": {
                        "superphenix.net/systemNetwork": "backend"
                      }
                    }
                  }
                },
                {
                  "networks": [
                    "fc00:100::1/128"
                  ]
                }
              ]
            },
            {
              "action": "Pass",
              "name": "cluster-dns",
              "ports": [
                {
                  "portNumber": {
                    "port": 53,
                    "protocol": "UDP"
                  }
                },
                {
                  "portNumber": {
                    "port": 53,
                    "protocol": "TCP"
                  }
                }
              ],
              "to": [
                {
                  "networks": [
                    "fd00:100::/96"
                  ]
                }
              ]
            },
            {
              "action": "Deny",
              "name": "ipv6",
              "ports": [
                {
                  "portRange": {
                    "end": 65535,
                    "protocol": "TCP",
                    "start": 1
                  }
                },
                {
                  "portRange": {
                    "end": 65535,
                    "protocol": "UDP",
                    "start": 1
                  }
                },
                {
                  "portRange": {
                    "end": 65535,
                    "protocol": "SCTP",
                    "start": 1
                  }
                }
              ],
              "to": [
                {
                  "networks": [
                    "::/0"
                  ]
                }
              ]
            }
          ],
          "priority": 10,
          "subject": {
            "pods": {
              "namespaceSelector": {},
              "podSelector": {
                "matchLabels": {
                  "superphenix.net/systemNetwork": "dualHomed"
                }
              }
            }
          },
          "tier": "Admin"
        }
      },
      {
        "apiVersion": "policy.networking.k8s.io/v1alpha2",
        "kind": "ClusterNetworkPolicy",
        "metadata": {
          "name": "system-network-baseline"
        },
        "spec": {
          "egress": [
            {
              "action": "Accept",
              "name": "gateway",
              "to": [
                {
                  "networks": [
                    "fc00:100::1/128"
                  ]
                }
              ]
            },
            {
              "action": "Deny",
              "name": "default-deny",
              "to": [
                {
                  "networks": [
                    "0.0.0.0/0",
                    "::/0"
                  ]
                }
              ]
            }
          ],
          "ingress": [
            {
              "action": "Deny",
              "from": [
                {
                  "namespaces": {}
                }
              ],
              "name": "default-deny"
            }
          ],
          "priority": 10,
          "subject": {
            "pods": {
              "namespaceSelector": {},
              "podSelector": {
                "matchLabels": {
                  "superphenix.net/systemNetwork": "backend"
                }
              }
            }
          },
          "tier": "Baseline"
        }
      }
    ],
    "features": {
      "ENABLE_ANP": true,
      "enableNetworkPolicies": true
    },
    "masterNodes": "invalid,invalid,invalid",
    "masterNodesLabels": {
      "node-role.kubernetes.io/control-plane": ""
    },
    "natGw": {
      "namePrefix": "nat-gateway"
    },
    "networking": {
      "join": {
        "cidr": {
          "v4": "100.64.0.0/12",
          "v6": "fd00:100:64::/112"
        }
      },
      "pods": {
        "cidr": {
          "v4": "10.0.0.0/12",
          "v6": "fd00:100:0000:0::/96"
        },
        "gateways": {
          "v4": "10.0.0.1",
          "v6": "fd00:100:0000:0::1"
        }
      },
      "services": {
        "cidr": {
          "v4": "10.16.0.0/12",
          "v6": "fd00:100:ffff:0::/112"
        }
      },
      "stack": "Dual"
    },
    "ovsOvn": {
      "disableModulesManagement": true,
      "ovnDirectory": "/var/lib/ovn",
      "ovsDirectory": "/var/lib/openvswitch"
    },
    "validatingWebhook": {
      "enabled": false
    }
  },
  "wave": "-100"
}
</pre>
</td>
			<td>Kube-OVN is used as the CNI for the workload layer</td>
		</tr>
		<tr>
			<td>apps.kubevirt</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "directory": {
    "recurse": true
  },
  "enabled": true,
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kubevirt-system",
  "path": "v1.7.3/",
  "repoURL": "https://github.com/super-phenix/kubevirt-manifests.git",
  "targetRevision": "HEAD",
  "wave": "5"
}
</pre>
</td>
			<td>KubeVirt: virtualization runtime that lets Kubernetes schedule VMs alongside containers.</td>
		</tr>
		<tr>
			<td>apps.kubevirt-config</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "kubevirt",
    "releaseName": "kubevirt-config"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kubevirt-system",
  "repoURL": "oci://ghcr.io/super-phenix/charts/kubevirt",
  "targetRevision": "0.1.0",
  "values": {
    "config": {
      "configuration": {
        "autoCPULimitNamespaceLabelSelector": {
          "matchExpressions": [
            {
              "key": "superphenix.net/projectID",
              "operator": "Exists"
            }
          ]
        },
        "cpuModel": "Broadwell-noTSX-IBRS",
        "developerConfiguration": {
          "cpuAllocationRatio": 10,
          "featureGates": [
            "BlockVolume",
            "ExpandDisks",
            "Snapshot",
            "HotplugVolumes",
            "GPU",
            "DisableMDEVConfiguration"
          ],
          "memoryOvercommit": 200
        },
        "evictionStrategy": "LiveMigrate",
        "ksmConfiguration": {
          "nodeLabelSelector": {}
        },
        "migrations": {
          "allowAutoConverge": true,
          "allowPostCopy": false,
          "allowWorkloadDisruption": false,
          "bandwidthPerMigration": "64Mi",
          "completionTimeoutPerGiB": 120,
          "parallelMigrationsPerCluster": 10,
          "parallelOutboundMigrationsPerNode": 10,
          "progressTimeout": 150
        },
        "network": {
          "binding": {
            "managedtap": {
              "domainAttachmentType": "managedTap"
            }
          }
        },
        "virtualMachineInstancesPerNode": 100,
        "vmRolloutStrategy": "LiveUpdate"
      },
      "imagePullPolicy": "IfNotPresent",
      "monitorAccount": "prometheus-kube-prometheus-prometheus",
      "monitorNamespace": "prometheus-system",
      "serviceMonitorNamespace": "kubevirt",
      "workloadUpdateStrategy": {
        "workloadUpdateMethods": [
          "LiveMigrate"
        ]
      }
    }
  },
  "wave": "5"
}
</pre>
</td>
			<td>KubeVirt configuration injected into the operator.</td>
		</tr>
		<tr>
			<td>apps.local-path-provisioner</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": false,
  "helm": {
    "chart": "local-path-provisioner",
    "releaseName": "local-path-provisioner"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "local-storage-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "oci://ghcr.io/rancher/local-path-provisioner/charts/local-path-provisioner",
  "targetRevision": "0.0.37",
  "values": {
    "storageClass": {
      "defaultClass": false,
      "name": "local-path",
      "nodePathmap": [
        {
          "node": "DEFAULT_PATH_FOR_NON_LISTED_NODES",
          "paths": [
            "/var/local-path-provisioner"
          ]
        }
      ]
    }
  },
  "wave": "0"
}
</pre>
</td>
			<td>Local Path Provisioner provides local storage using host paths. This is useful for VM/containers that need a lot of IOPS and/or throughput. The drawback is that those VM/containers can't be scheduled elsewhere than the node on which they landed. If that node is wiped, the data is also lost.</td>
		</tr>
		<tr>
			<td>apps.loki</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": false,
  "helm": {
    "chart": "loki",
    "releaseName": "loki"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "loki-system",
  "repoURL": "https://grafana.github.io/helm-charts",
  "targetRevision": "6.43.0",
  "values": {
    "backend": {
      "replicas": 0
    },
    "bloomCompactor": {
      "replicas": 0
    },
    "bloomGateway": {
      "replicas": 0
    },
    "chunksCache": {
      "enabled": false
    },
    "compactor": {
      "replicas": 0
    },
    "deploymentMode": "SingleBinary",
    "distributor": {
      "replicas": 0
    },
    "gateway": {
      "enabled": false
    },
    "global": {
      "clusterDomain": "",
      "dnsNamespace": "kube-system",
      "dnsService": "coredns"
    },
    "indexGateway": {
      "replicas": 0
    },
    "ingester": {
      "replicas": 0
    },
    "loki": {
      "auth_enabled": true,
      "commonConfig": {
        "replication_factor": 1
      },
      "compactor": {
        "compaction_interval": "10m",
        "delete_request_store": "filesystem",
        "retention_delete_delay": "2h",
        "retention_delete_worker_count": 150,
        "retention_enabled": true
      },
      "limits_config": {
        "retention_period": "14d"
      },
      "schemaConfig": {
        "configs": [
          {
            "from": "2024-12-01",
            "index": {
              "period": "24h",
              "prefix": "loki_index_"
            },
            "object_store": "filesystem",
            "schema": "v13",
            "store": "tsdb"
          }
        ]
      },
      "storage": {
        "type": "filesystem"
      }
    },
    "lokiCanary": {
      "enabled": false
    },
    "minio": {
      "enabled": false
    },
    "monitoring": {
      "serviceMonitor": {
        "enabled": true
      }
    },
    "querier": {
      "replicas": 0
    },
    "queryFrontend": {
      "replicas": 0
    },
    "queryScheduler": {
      "replicas": 0
    },
    "read": {
      "replicas": 0
    },
    "resultsCache": {
      "enabled": false
    },
    "singleBinary": {
      "persistence": {
        "enableStatefulSetAutoDeletePVC": false,
        "size": "50Gi"
      },
      "replicas": 1
    },
    "test": {
      "enabled": false
    },
    "write": {
      "replicas": 0
    }
  },
  "wave": "100"
}
</pre>
</td>
			<td>Loki: log aggregation backend with a Prometheus-like query language (LogQL).</td>
		</tr>
		<tr>
			<td>apps.misc</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": [
      "SkipDryRunOnMissingResource=true"
    ]
  },
  "enabled": true,
  "helm": {
    "chart": "misc",
    "releaseName": "misc"
  },
  "namespace": "default",
  "repoURL": "ghcr.io/super-phenix/charts",
  "targetRevision": "0.0.0",
  "values": {
    "effectiveMode": "{{ include \"superphenix-system.effectiveMode\" . }}",
    "modes": {
      "external-subnet": [
        "Hyperconverged",
        "DecoupledWorkload"
      ],
      "external-subnet-nad": [
        "Hyperconverged",
        "DecoupledWorkload"
      ]
    },
    "objects": {
      "external-subnet": {
        "apiVersion": "kubeovn.io/v1",
        "kind": "Subnet",
        "metadata": {
          "name": "external-subnet"
        },
        "spec": {
          "cidrBlock": "192.168.1.0/24",
          "excludeIps": [
            "192.168.1.0..192.168.1.200",
            "192.168.1.254"
          ],
          "gateway": "192.168.1.254",
          "protocol": "IPv4",
          "provider": "external-subnet.kube-system"
        }
      },
      "external-subnet-nad": {
        "apiVersion": "k8s.cni.cncf.io/v1",
        "kind": "NetworkAttachmentDefinition",
        "metadata": {
          "name": "external-subnet",
          "namespace": "kube-system"
        },
        "spec": {
          "config": "{ \"cniVersion\": \"0.3.0\", \"type\": \"macvlan\", \"master\": \"enp0s31f6\", \"mode\": \"bridge\", \"ipam\": { \"type\": \"kube-ovn\", \"server_socket\": \"/run/openvswitch/kube-ovn-daemon.sock\", \"provider\": \"external-subnet.kube-system\" } }"
        }
      }
    }
  },
  "wave": "100"
}
</pre>
</td>
			<td>misc: arbitrary YAML objects passed through the values. Useful to create objects on the clusters for anything not natively supported by other charts.</td>
		</tr>
		<tr>
			<td>apps.misc.values.objects.external-subnet</td>
			<td>object</td>
			<td><pre lang="json">
{
  "apiVersion": "kubeovn.io/v1",
  "kind": "Subnet",
  "metadata": {
    "name": "external-subnet"
  },
  "spec": {
    "cidrBlock": "192.168.1.0/24",
    "excludeIps": [
      "192.168.1.0..192.168.1.200",
      "192.168.1.254"
    ],
    "gateway": "192.168.1.254",
    "protocol": "IPv4",
    "provider": "external-subnet.kube-system"
  }
}
</pre>
</td>
			<td>This is the physical network in which the NAT gateways will be created. The NAT gateways will take IPs at random within that subnet, so ensure the `excludeIps field encompasses any IPs that are already in use. Ideally, the range of that subnet (or part of it) must be reserved to SPX.</td>
		</tr>
		<tr>
			<td>apps.multus</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "multus",
    "releaseName": "multus"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kube-system",
  "repoURL": "oci://ghcr.io/super-phenix/charts/multus",
  "targetRevision": "0.1.0",
  "values": {
    "tolerations": [
      {
        "effect": "NoSchedule",
        "operator": "Exists"
      },
      {
        "effect": "NoExecute",
        "operator": "Exists"
      }
    ]
  },
  "wave": "-100"
}
</pre>
</td>
			<td>Multus CNI meta-plugin, enables multi-homed pods and VMs.</td>
		</tr>
		<tr>
			<td>apps.network-policy-api-v1alpha1</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kube-system",
  "path": "config/crd/experimental",
  "repoURL": "https://github.com/kubernetes-sigs/network-policy-api.git",
  "targetRevision": "v0.1.8",
  "wave": "-110"
}
</pre>
</td>
			<td>network-policy-api v1alpha1 CRDs (AdminNetworkPolicy, BaselineAdminNetworkPolicy), watched by Kube-OVN. Must match the network-policy-api version of the Kube-OVN release.</td>
		</tr>
		<tr>
			<td>apps.network-policy-api-v1alpha2</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kube-system",
  "path": "config/crd/experimental",
  "repoURL": "https://github.com/kubernetes-sigs/network-policy-api.git",
  "targetRevision": "3910463a568629fe7e22688451eceaa47759c7a9",
  "wave": "-110"
}
</pre>
</td>
			<td>network-policy-api v1alpha2 CRD (ClusterNetworkPolicy), watched by Kube-OVN. Pinned to the untagged commit Kube-OVN v1.16 is built against.</td>
		</tr>
		<tr>
			<td>apps.permify</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "enabled": true,
    "prune": true,
    "selfHeal": true
  },
  "enabled": true,
  "helm": {
    "chart": "permify",
    "releaseName": "permify"
  },
  "modes": [
    "Management"
  ],
  "repoURL": "https://permify.github.io/helm-charts",
  "targetRevision": "0.3.9",
  "values": {
    "app": {
      "database": {
        "engine": "postgres",
        "garbage_collection": {
          "enabled": false
        },
        "uri": "postgres://superphenix:{{ (index $.Values.apps \"postgres\").values.auth.password }}@postgres.{{ $.Release.Namespace }}:5432/permify"
      },
      "distributed": {
        "address": "permify.{{ $.Release.Namespace }}.svc:5000",
        "enabled": false,
        "port": 5000
      }
    },
    "replicaCount": 1
  }
}
</pre>
</td>
			<td>Permify: authorization service consulted by the Superphenix API to enforce permissions.</td>
		</tr>
		<tr>
			<td>apps.permify.values.app.database</td>
			<td>object</td>
			<td><pre lang="json">
{
  "engine": "postgres",
  "garbage_collection": {
    "enabled": false
  },
  "uri": "postgres://superphenix:{{ (index $.Values.apps \"postgres\").values.auth.password }}@postgres.{{ $.Release.Namespace }}:5432/permify"
}
</pre>
</td>
			<td>Database connection used to store Permify tuples and schemas.</td>
		</tr>
		<tr>
			<td>apps.permify.values.app.distributed</td>
			<td>object</td>
			<td><pre lang="json">
{
  "address": "permify.{{ $.Release.Namespace }}.svc:5000",
  "enabled": false,
  "port": 5000
}
</pre>
</td>
			<td>Distributed mode is disabled (single-instance deployment).</td>
		</tr>
		<tr>
			<td>apps.permify.values.replicaCount</td>
			<td>int</td>
			<td><pre lang="json">
1
</pre>
</td>
			<td>Number of instances of Permify to run.</td>
		</tr>
		<tr>
			<td>apps.policies</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "spx-policies",
    "releaseName": "spx-policies"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "kube-system",
  "repoURL": "oci://ghcr.io/super-phenix/charts/spx-policies",
  "targetRevision": ""
}
</pre>
</td>
			<td>spx-policies: Kyverno policies that enforce Superphenix RFCs and protect against known bugs and attacks.</td>
		</tr>
		<tr>
			<td>apps.postgres</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "enabled": true,
    "prune": true,
    "selfHeal": true
  },
  "enabled": true,
  "helm": {
    "chart": "postgres",
    "releaseName": "postgres"
  },
  "modes": [
    "Management"
  ],
  "repoURL": "oci://registry-1.docker.io/cloudpirates/postgres",
  "targetRevision": "0.19.12",
  "values": {
    "auth": {
      "database": "superphenix",
      "password": "changeme!",
      "username": "superphenix"
    },
    "initdb": {
      "scripts": {
        "setup.sql": "CREATE DATABASE kratos;\nCREATE DATABASE permify;\nGRANT ALL PRIVILEGES ON DATABASE kratos TO superphenix;\nGRANT ALL PRIVILEGES ON DATABASE permify TO superphenix;\n"
      }
    },
    "persistence": {
      "size": "8Gi"
    }
  }
}
</pre>
</td>
			<td>PostgreSQL: shared database backing the Superphenix API, Kratos and Permify.</td>
		</tr>
		<tr>
			<td>apps.postgres.values.auth</td>
			<td>object</td>
			<td><pre lang="json">
{
  "database": "superphenix",
  "password": "changeme!",
  "username": "superphenix"
}
</pre>
</td>
			<td>Primary user/database credentials. SECURITY: `password` MUST be overridden per environment.</td>
		</tr>
		<tr>
			<td>apps.postgres.values.initdb</td>
			<td>object</td>
			<td><pre lang="json">
{
  "scripts": {
    "setup.sql": "CREATE DATABASE kratos;\nCREATE DATABASE permify;\nGRANT ALL PRIVILEGES ON DATABASE kratos TO superphenix;\nGRANT ALL PRIVILEGES ON DATABASE permify TO superphenix;\n"
  }
}
</pre>
</td>
			<td>Additional databases created at initialization for Kratos and Permify.</td>
		</tr>
		<tr>
			<td>apps.postgres.values.persistence</td>
			<td>object</td>
			<td><pre lang="json">
{
  "size": "8Gi"
}
</pre>
</td>
			<td>Persistent volume size. Sufficient for most deployments.</td>
		</tr>
		<tr>
			<td>apps.prometheus-stack</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": [
      "ServerSideApply=true"
    ]
  },
  "enabled": true,
  "helm": {
    "chart": "kube-prometheus-stack",
    "releaseName": "prometheus"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "prometheus-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "https://prometheus-community.github.io/helm-charts",
  "targetRevision": "93.1.1",
  "values": {
    "alertmanager": {
      "enabled": false
    },
    "defaultRules": {
      "create": false
    },
    "grafana": {
      "additionalDataSources": [
        {
          "editable": false,
          "jsonData": {
            "httpHeaderName1": "X-Scope-OrgID"
          },
          "name": "Loki",
          "secureJsonData": {
            "httpHeaderValue1": "1"
          },
          "type": "loki",
          "url": "http://loki.loki-system:3100"
        }
      ],
      "adminPassword": "",
      "dashboardProviders": {
        "dashboardproviders.yaml": {
          "apiVersion": 1,
          "providers": [
            {
              "disableDeletion": false,
              "editable": true,
              "folder": "",
              "name": "default",
              "options": {
                "path": "/var/lib/grafana/dashboards/default"
              },
              "orgId": 1,
              "type": "file"
            }
          ]
        }
      },
      "dashboards": {
        "default": {
          "ceph-cluster": {
            "datasource": [
              {
                "name": "DS_PROMETHEUS",
                "value": "prometheus"
              }
            ],
            "gnetId": 2842,
            "revision": 18
          },
          "ceph-osd": {
            "datasource": [
              {
                "name": "DS_PROMETHEUS",
                "value": "prometheus"
              }
            ],
            "gnetId": 5336,
            "revision": 9
          },
          "ceph-pools": {
            "datasource": [
              {
                "name": "DS_PROMETHEUS",
                "value": "prometheus"
              }
            ],
            "gnetId": 5342,
            "revision": 9
          },
          "cert-manager": {
            "gnetId": 20842,
            "revision": 3
          },
          "cilium-agent": {
            "datasource": [
              {
                "name": "DS_PROMETHEUS",
                "value": "prometheus"
              }
            ],
            "url": "https://raw.githubusercontent.com/cilium/cilium/v1.20.4/install/kubernetes/cilium/files/cilium-agent/dashboards/cilium-dashboard.json"
          },
          "cilium-operator": {
            "datasource": [
              {
                "name": "DS_PROMETHEUS",
                "value": "prometheus"
              }
            ],
            "url": "https://raw.githubusercontent.com/cilium/cilium/v1.20.4/install/kubernetes/cilium/files/cilium-operator/dashboards/cilium-operator-dashboard.json"
          },
          "kernel-events": {
            "json": "{\n  \"title\": \"Kernel logs and Kubernetes events\",\n  \"uid\": \"spx-kernel-events\",\n  \"schemaVersion\": 39,\n  \"editable\": true,\n  \"time\": {\"from\": \"now-6h\", \"to\": \"now\"},\n  \"refresh\": \"1m\",\n  \"templating\": {\"list\": [\n    {\"name\": \"datasource\", \"type\": \"datasource\", \"query\": \"loki\", \"label\": \"Datasource\"},\n    {\"name\": \"node\", \"type\": \"query\", \"label\": \"Node\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"refresh\": 2, \"includeAll\": true, \"allValue\": \".+\", \"multi\": true, \"current\": {\"text\": \"All\", \"value\": \"$__all\"}, \"query\": {\"refId\": \"node\", \"type\": 1, \"label\": \"node_name\", \"stream\": \"{job=\\\"kernel\\\"}\"}},\n    {\"name\": \"level\", \"type\": \"custom\", \"label\": \"Kernel level\", \"query\": \"emerg,alert,crit,err,warning,notice,info,debug\", \"multi\": true, \"includeAll\": true, \"current\": {\"text\": [\"emerg\", \"alert\", \"crit\", \"err\", \"warning\"], \"value\": [\"emerg\", \"alert\", \"crit\", \"err\", \"warning\"]}},\n    {\"name\": \"type\", \"type\": \"custom\", \"label\": \"Event type\", \"query\": \"Warning,Normal\", \"multi\": true, \"includeAll\": true, \"current\": {\"text\": [\"Warning\"], \"value\": [\"Warning\"]}}\n  ]},\n  \"panels\": [\n    {\"id\": 1, \"type\": \"timeseries\", \"title\": \"Kernel errors by node\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"gridPos\": {\"h\": 8, \"w\": 12, \"x\": 0, \"y\": 0}, \"fieldConfig\": {\"defaults\": {\"custom\": {\"drawStyle\": \"bars\", \"fillOpacity\": 80, \"stacking\": {\"mode\": \"normal\"}}, \"decimals\": 0, \"min\": 0}, \"overrides\": []}, \"targets\": [{\"refId\": \"A\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"queryType\": \"range\", \"expr\": \"sum by (node_name) (count_over_time({job=\\\"kernel\\\", node_name=~\\\"$node\\\", level=~\\\"emerg|alert|crit|err\\\"}[$__auto]))\"}]},\n    {\"id\": 2, \"type\": \"timeseries\", \"title\": \"Warning events by namespace\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"gridPos\": {\"h\": 8, \"w\": 12, \"x\": 12, \"y\": 0}, \"fieldConfig\": {\"defaults\": {\"custom\": {\"drawStyle\": \"bars\", \"fillOpacity\": 80, \"stacking\": {\"mode\": \"normal\"}}, \"decimals\": 0, \"min\": 0}, \"overrides\": []}, \"targets\": [{\"refId\": \"A\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"queryType\": \"range\", \"expr\": \"sum by (namespace) (count_over_time({job=\\\"kubernetes-events\\\", type=\\\"Warning\\\"}[$__auto]))\"}]},\n    {\"id\": 3, \"type\": \"logs\", \"title\": \"Kernel logs\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"gridPos\": {\"h\": 12, \"w\": 24, \"x\": 0, \"y\": 8}, \"options\": {\"showTime\": true, \"showLabels\": false, \"wrapLogMessage\": true, \"sortOrder\": \"Descending\", \"enableLogDetails\": true}, \"targets\": [{\"refId\": \"A\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"queryType\": \"range\", \"expr\": \"{job=\\\"kernel\\\", node_name=~\\\"$node\\\", level=~\\\"$level\\\"}\"}]},\n    {\"id\": 4, \"type\": \"logs\", \"title\": \"Kubernetes events\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"gridPos\": {\"h\": 12, \"w\": 24, \"x\": 0, \"y\": 20}, \"options\": {\"showTime\": true, \"showLabels\": false, \"wrapLogMessage\": true, \"sortOrder\": \"Descending\", \"enableLogDetails\": true}, \"targets\": [{\"refId\": \"A\", \"datasource\": {\"type\": \"loki\", \"uid\": \"${datasource}\"}, \"queryType\": \"range\", \"expr\": \"{job=\\\"kubernetes-events\\\", type=~\\\"$type\\\"} | json | line_format `{{ \"{{.namespace}} {{.kind}}/{{.name}} {{.reason}}: {{.msg}}\" }}`\"}]}\n  ]\n}\n"
          },
          "kubevirt-control-plane": {
            "url": "https://raw.githubusercontent.com/kubevirt/monitoring/8e5747515aa4584e6cb7a83701798a55b7db2e1c/dashboards/grafana/kubevirt-control-plane.json"
          },
          "kubevirt-vm": {
            "datasource": [
              {
                "name": "DS_PROMETHEUS",
                "value": "prometheus"
              },
              {
                "name": "VAR_DEFAULT_CPU_FREQUENCY_MEGA_HERTZ",
                "value": "3000"
              }
            ],
            "gnetId": 25834,
            "revision": 1
          },
          "velero": {
            "gnetId": 16829,
            "revision": 5
          }
        }
      },
      "defaultCurlOptions": "-sf",
      "ingress": {
        "annotations": {
          "cert-manager.io/cluster-issuer": "letsencrypt"
        },
        "enabled": true,
        "hosts": [
          "invalid"
        ],
        "tls": [
          {
            "hosts": [
              "invalid"
            ],
            "secretName": "grafana-tls"
          }
        ]
      },
      "sidecar": {
        "dashboards": {
          "enabled": true,
          "searchNamespace": "ALL"
        }
      }
    },
    "kubeControllerManager": {
      "service": {
        "selector": {
          "k8s-app": "kube-controller-manager"
        }
      }
    },
    "kubeEtcd": {
      "service": {
        "selector": {
          "k8s-app": "kube-controller-manager"
        }
      },
      "serviceMonitor": {
        "metricRelabelings": [
          {
            "action": "labeldrop",
            "regex": "pod"
          }
        ],
        "relabelings": [
          {
            "action": "replace",
            "regex": "^(.*)$",
            "replacement": "$1",
            "separator": ";",
            "sourceLabels": [
              "__meta_kubernetes_pod_node_name"
            ],
            "targetLabel": "nodename"
          }
        ]
      }
    },
    "kubeScheduler": {
      "service": {
        "selector": {
          "k8s-app": "kube-scheduler"
        }
      }
    },
    "prometheus": {
      "prometheusSpec": {
        "podMonitorSelectorNilUsesHelmValues": false,
        "retention": "30d",
        "retentionSize": "45GB",
        "serviceMonitorSelectorNilUsesHelmValues": false,
        "storageSpec": {
          "volumeClaimTemplate": {
            "spec": {
              "resources": {
                "requests": {
                  "storage": "50Gi"
                }
              }
            }
          }
        }
      }
    }
  },
  "wave": "100"
}
</pre>
</td>
			<td>kube-prometheus-stack: metrics collection, storage and Grafana dashboards.</td>
		</tr>
		<tr>
			<td>apps.promtail</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": true,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": false,
  "helm": {
    "chart": "promtail",
    "releaseName": "promtail"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "promtail-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "https://grafana.github.io/helm-charts",
  "targetRevision": "6.17.1",
  "values": {
    "config": {
      "clients": [
        {
          "tenant_id": 1,
          "url": "http://loki.loki-system:3100/loki/api/v1/push"
        }
      ]
    },
    "serviceMonitor": {
      "enabled": true
    }
  },
  "wave": "100"
}
</pre>
</td>
			<td>Promtail: node-local agent that ships container logs to Loki. Deprecated: it is EOL on Grafana's side and replaced by `alloy`. Do not run both, or container logs are collected twice. The deletion finalizer is set so that disabling this app also removes its resources. It must be synced on the live Application before the app is disabled.</td>
		</tr>
		<tr>
			<td>apps.rook-connection</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": [
      "RespectIgnoreDifferences=true"
    ]
  },
  "enabled": true,
  "helm": {
    "chart": "spx-rook-connection",
    "releaseName": "spx-rook-connection"
  },
  "ignoreDifferences": [
    {
      "jsonPointers": [
        "/data/data",
        "/data/mapping"
      ],
      "kind": "ConfigMap"
    }
  ],
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "rook-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "path": ".",
  "repoURL": "oci://ghcr.io/super-phenix/charts/spx-rook-connection",
  "targetRevision": "",
  "values": {
    "clusters": [
      {
        "blockPools": [
          {
            "name": "spx-rbd-3x",
            "storageClasses": [
              {
                "default": true,
                "fs": "ext4",
                "name": "spx-rbd-3x"
              }
            ]
          }
        ],
        "clusterID": "spx-storage",
        "csi": {
          "rbdNodeSecretName": "rook-csi-rbd-node",
          "rbdProvisionerSecretName": "rook-csi-rbd-provisioner",
          "secretNamespace": "spx-storage"
        },
        "enabled": "{{ eq $.Values.cluster.deploymentTopology \"Hyperconverged\" }}",
        "local": true,
        "name": "spx-storage"
      }
    ]
  },
  "wave": "0"
}
</pre>
</td>
			<td>Rook connection to a Ceph cluster. Deployed on hyperconverged clusters and workload clusters that consume storage from a remote storage cluster.</td>
		</tr>
		<tr>
			<td>apps.rook-connection.values.clusters[0]</td>
			<td>object</td>
			<td><pre lang="json">
{
  "blockPools": [
    {
      "name": "spx-rbd-3x",
      "storageClasses": [
        {
          "default": true,
          "fs": "ext4",
          "name": "spx-rbd-3x"
        }
      ]
    }
  ],
  "clusterID": "spx-storage",
  "csi": {
    "rbdNodeSecretName": "rook-csi-rbd-node",
    "rbdProvisionerSecretName": "rook-csi-rbd-provisioner",
    "secretNamespace": "spx-storage"
  },
  "enabled": "{{ eq $.Values.cluster.deploymentTopology \"Hyperconverged\" }}",
  "local": true,
  "name": "spx-storage"
}
</pre>
</td>
			<td>This is the configuration for the local Ceph cluster when running hyperconverged. If you're adding an override to connect another Ceph cluster, remember to copy and paste this configuration to avoid losing the default values.</td>
		</tr>
		<tr>
			<td>apps.rook-local-cluster</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "rook-ceph-cluster",
    "releaseName": "rook-local-cluster"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage"
  ],
  "namespace": "spx-storage",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "https://charts.rook.io/release",
  "targetRevision": "1.18.11",
  "values": {
    "cephBlockPools": [
      {
        "name": "spx-rbd-3x",
        "spec": {
          "enableCrushUpdates": true,
          "enableRBDStats": true,
          "failureDomain": "host",
          "replicated": {
            "size": 3
          }
        },
        "storageClass": {
          "allowVolumeExpansion": true,
          "enabled": "{{- eq (include \"superphenix-system.effectiveMode\" $) \"DecoupledStorage\" | ternary \"true\" \"\" -}}",
          "isDefault": true,
          "mountOptions": [
            "discard"
          ],
          "name": "spx-storage.spx-rbd-3x",
          "parameters": {
            "csi.storage.k8s.io/controller-expand-secret-name": "rook-csi-rbd-provisioner",
            "csi.storage.k8s.io/controller-expand-secret-namespace": "spx-storage",
            "csi.storage.k8s.io/controller-publish-secret-name": "rook-csi-rbd-provisioner",
            "csi.storage.k8s.io/controller-publish-secret-namespace": "spx-storage",
            "csi.storage.k8s.io/fstype": "ext4",
            "csi.storage.k8s.io/node-stage-secret-name": "rook-csi-rbd-node",
            "csi.storage.k8s.io/node-stage-secret-namespace": "spx-storage",
            "csi.storage.k8s.io/provisioner-secret-name": "rook-csi-rbd-provisioner",
            "csi.storage.k8s.io/provisioner-secret-namespace": "spx-storage",
            "imageFeatures": "layering,fast-diff,object-map,deep-flatten,exclusive-lock",
            "imageFormat": "2"
          },
          "reclaimPolicy": "Delete",
          "volumeBindingMode": "Immediate"
        }
      }
    ],
    "cephClusterSpec": {
      "cephConfig": {
        "global": {
          "rbd_mirroring_max_mirroring_snapshots": "30",
          "rbd_move_to_trash_on_remove": "true",
          "rbd_move_to_trash_on_remove_expire_seconds": "604800"
        }
      },
      "cephVersion": {
        "image": "quay.io/ceph/ceph:v19.2.4"
      },
      "crashCollector": {
        "daysToRetain": 30,
        "disable": false
      },
      "dashboard": {
        "enabled": true,
        "prometheusEndpoint": "http://prometheus-kube-prometheus-prometheus.prometheus-system:9090",
        "prometheusEndpointSSLVerify": false,
        "ssl": false
      },
      "network": {
        "ipFamily": "IPv4",
        "provider": "host"
      },
      "storage": {
        "useAllDevices": true
      }
    },
    "cephFileSystems": [],
    "cephObjectStores": [],
    "clusterName": "{{ $.Values.cluster.name }}",
    "ingress": {
      "dashboard": {
        "annotations": {
          "cert-manager.io/cluster-issuer": "letsencrypt"
        },
        "host": {
          "name": "ceph.example.org",
          "path": "/"
        },
        "tls": [
          {
            "hosts": [
              "ceph.example.org"
            ],
            "secretName": "ceph-dashboard-tls"
          }
        ]
      }
    },
    "monitoring": {
      "enabled": true
    },
    "operatorNamespace": "rook-system",
    "toolbox": {
      "enabled": true
    }
  },
  "wave": "0"
}
</pre>
</td>
			<td>Local Rook/Ceph cluster deployed on storage-capable clusters (hyperconverged or decoupled storage).</td>
		</tr>
		<tr>
			<td>apps.rook-operator</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "rook-ceph",
    "releaseName": "rook-operator"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "rook-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "https://charts.rook.io/release",
  "targetRevision": "1.18.11",
  "values": {
    "csi": {
      "csiAddons": {
        "enabled": true
      },
      "enableCSIHostNetwork": true,
      "enableCephfsDriver": false,
      "enableOMAPGenerator": true,
      "rookUseCsiOperator": true,
      "serviceMonitor": {
        "enabled": true
      }
    },
    "discoveryDaemonInterval": "5m",
    "enableDiscoveryDaemon": "{{- has (include \"superphenix-system.effectiveMode\" $) (list \"Hyperconverged\" \"DecoupledStorage\") | ternary \"true\" \"false\" -}}",
    "enforceHostNetwork": true,
    "monitoring": {
      "enabled": true
    },
    "obcAllowAdditionalConfigFields": "maxObjects,maxSize,bucketMaxObjects,bucketMaxSize,bucketPolicy,bucketLifecycle",
    "useOperatorHostNetwork": true
  },
  "wave": "-5"
}
</pre>
</td>
			<td>Rook operator, required on any cluster that interacts with Ceph/Rook. Workload clusters need it to provision an external connection to a centralized storage cluster; centralized storage clusters need it to provision a local Ceph cluster that acts as the remote backend for "client" clusters.</td>
		</tr>
		<tr>
			<td>apps.snapscheduler</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "snapscheduler",
    "releaseName": "snapscheduler"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "snapscheduler-system",
  "repoURL": "https://backube.github.io/helm-charts/",
  "targetRevision": "3.5.0",
  "values": {
    "enableOwnerReferences": true,
    "replicaCount": 2
  },
  "wave": "0"
}
</pre>
</td>
			<td>snapscheduler: periodic VolumeSnapshot scheduler for PVCs.</td>
		</tr>
		<tr>
			<td>apps.superphenix-api</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "enabled": true,
    "prune": true,
    "selfHeal": true
  },
  "enabled": true,
  "helm": {
    "chart": "superphenix-api",
    "releaseName": "superphenix-api"
  },
  "modes": [
    "Management"
  ],
  "repoURL": "oci://ghcr.io/super-phenix/charts/superphenix-api",
  "targetRevision": "",
  "values": {
    "config": {
      "argoCdUrl": "https://argocd.example.org",
      "argoController": {
        "appProjectNamespace": "{{ $.Release.Namespace }}"
      },
      "authentication": {
        "kratosEndpoint": "http://kratos-public.{{ $.Release.Namespace }}.svc.cluster.local"
      },
      "azs": {
        "local": {
          "authSecret": "secret!",
          "controllerUrl": "http://superphenix-controller.{{ (index $.Values.apps \"superphenix-controller\").namespace }}.svc.cluster.local:8080",
          "destination": "in-cluster",
          "name": "Local AZ"
        }
      },
      "database": {
        "database": "superphenix",
        "host": "postgres.{{ $.Release.Namespace }}.svc",
        "password": "{{ $.Values.apps.postgres.values.auth.password }}",
        "port": 5432,
        "username": "superphenix"
      },
      "permify": {
        "url": "permify.{{ $.Release.Namespace }}.svc:3478"
      },
      "productsConfig": {
        "argoApp": {
          "dbaas": {
            "versions": {}
          },
          "kubernetes": {
            "azDomains": {
              "local": {
                "external": "%s.{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
                "internal": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
              }
            },
            "versions": {
              "0.0.0": {
                "kubeVersions": [
                  {
                    "version": "v1.37.4"
                  },
                  {
                    "version": "v1.36.3"
                  },
                  {
                    "version": "v1.35.5"
                  }
                ],
                "repo": {
                  "chart": "sfs-kaas",
                  "repoURL": "ghcr.io/super-phenix/charts",
                  "targetRevision": "0.0.0"
                }
              },
              "0.10.0": {
                "kubeVersions": [
                  {
                    "version": "v1.36.3"
                  },
                  {
                    "version": "v1.35.5"
                  }
                ],
                "repo": {
                  "chart": "sfs-kaas",
                  "repoURL": "ghcr.io/super-phenix/charts",
                  "targetRevision": "0.10.0"
                }
              },
              "0.11.0": {
                "kubeVersions": [
                  {
                    "version": "v1.37.4"
                  },
                  {
                    "version": "v1.36.3"
                  },
                  {
                    "version": "v1.35.5"
                  }
                ],
                "repo": {
                  "chart": "sfs-kaas",
                  "repoURL": "ghcr.io/super-phenix/charts",
                  "targetRevision": "0.11.0"
                }
              }
            }
          }
        }
      },
      "session": {
        "cookies": {
          "domain": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
        },
        "cors": {
          "allowedOrigins": [
            "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
          ]
        },
        "defaultReturnUrl": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/callback"
      },
      "swagger": {
        "baseURL": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
      },
      "userSettings": {
        "enableProjectDefaultResources": true,
        "userIsActiveOnCreate": true
      }
    },
    "ingress": {
      "annotations": {
        "nginx.ingress.kubernetes.io/rewrite-target": "/$2"
      },
      "enabled": true,
      "hosts": [
        {
          "host": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
          "paths": [
            {
              "path": "/api(/|$)(.*)"
            }
          ]
        }
      ],
      "tls": [
        {
          "hosts": [
            "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
          ],
          "secretName": "superphenix-api-tls"
        }
      ]
    }
  }
}
</pre>
</td>
			<td>Superphenix API: backend serving the console and CLI, persists to PostgreSQL and delegates auth to Permify/Kratos.</td>
		</tr>
		<tr>
			<td>apps.superphenix-api.values.config.database</td>
			<td>object</td>
			<td><pre lang="json">
{
  "database": "superphenix",
  "host": "postgres.{{ $.Release.Namespace }}.svc",
  "password": "{{ $.Values.apps.postgres.values.auth.password }}",
  "port": 5432,
  "username": "superphenix"
}
</pre>
</td>
			<td>Database storing users, organizations, projects and other API state.</td>
		</tr>
		<tr>
			<td>apps.superphenix-api.values.config.permify</td>
			<td>object</td>
			<td><pre lang="json">
{
  "url": "permify.{{ $.Release.Namespace }}.svc:3478"
}
</pre>
</td>
			<td>Permify endpoint used for authorization checks.</td>
		</tr>
		<tr>
			<td>apps.superphenix-api.values.config.productsConfig.argoApp.dbaas.versions</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>DBaaS profiles keyed by the minimum SPX version of the AZ they apply to, like the KaaS ones. AZs older than every profile don't offer databases. Empty by default: set it with `apps.cnpg.enabled`.</td>
		</tr>
		<tr>
			<td>apps.superphenix-api.values.config.productsConfig.argoApp.kubernetes.versions</td>
			<td>object</td>
			<td><pre lang="json">
{
  "0.0.0": {
    "kubeVersions": [
      {
        "version": "v1.37.4"
      },
      {
        "version": "v1.36.3"
      },
      {
        "version": "v1.35.5"
      }
    ],
    "repo": {
      "chart": "sfs-kaas",
      "repoURL": "ghcr.io/super-phenix/charts",
      "targetRevision": "0.0.0"
    }
  },
  "0.10.0": {
    "kubeVersions": [
      {
        "version": "v1.36.3"
      },
      {
        "version": "v1.35.5"
      }
    ],
    "repo": {
      "chart": "sfs-kaas",
      "repoURL": "ghcr.io/super-phenix/charts",
      "targetRevision": "0.10.0"
    }
  },
  "0.11.0": {
    "kubeVersions": [
      {
        "version": "v1.37.4"
      },
      {
        "version": "v1.36.3"
      },
      {
        "version": "v1.35.5"
      }
    ],
    "repo": {
      "chart": "sfs-kaas",
      "repoURL": "ghcr.io/super-phenix/charts",
      "targetRevision": "0.11.0"
    }
  }
}
</pre>
</td>
			<td>KaaS profiles keyed by the minimum SPX version of the AZ they apply to. An AZ uses the profile with the highest key lower than or equal to its version.</td>
		</tr>
		<tr>
			<td>apps.superphenix-api.values.ingress</td>
			<td>object</td>
			<td><pre lang="json">
{
  "annotations": {
    "nginx.ingress.kubernetes.io/rewrite-target": "/$2"
  },
  "enabled": true,
  "hosts": [
    {
      "host": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
      "paths": [
        {
          "path": "/api(/|$)(.*)"
        }
      ]
    }
  ],
  "tls": [
    {
      "hosts": [
        "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
      ],
      "secretName": "superphenix-api-tls"
    }
  ]
}
</pre>
</td>
			<td>Expose the API publicly</td>
		</tr>
		<tr>
			<td>apps.superphenix-console</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "enabled": true,
    "prune": true,
    "selfHeal": true
  },
  "enabled": true,
  "helm": {
    "chart": "superphenix-console",
    "releaseName": "superphenix-console"
  },
  "modes": [
    "Management"
  ],
  "repoURL": "oci://ghcr.io/super-phenix/charts/superphenix-console",
  "targetRevision": "0.8.0",
  "values": {
    "config": {
      "apiUrl": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}/api",
      "authUrl": "https://{{ (index $.Values.apps \"superphenix-console\").values.domain }}/accounts"
    },
    "domain": "console.example.org",
    "ingress": {
      "enabled": true,
      "hosts": [
        {
          "host": "{{ (index $.Values.apps \"superphenix-console\").values.domain }}",
          "paths": [
            {
              "path": "/"
            }
          ]
        }
      ],
      "tls": [
        {
          "hosts": [
            "{{ (index $.Values.apps \"superphenix-console\").values.domain }}"
          ],
          "secretName": "superphenix-console-tls"
        }
      ]
    }
  }
}
</pre>
</td>
			<td>Superphenix Console: web UI exposed to end users.</td>
		</tr>
		<tr>
			<td>apps.superphenix-console.values.domain</td>
			<td>string</td>
			<td><pre lang="json">
"console.example.org"
</pre>
</td>
			<td>Public domain the console is exposed on. This value is also used to configure the API and Kratos.</td>
		</tr>
		<tr>
			<td>apps.superphenix-controller</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": [
      "SkipDryRunOnMissingResource=true"
    ]
  },
  "enabled": true,
  "helm": {
    "chart": "superphenix-controller",
    "releaseName": "superphenix-controller"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "superphenix-system",
  "repoURL": "ghcr.io/super-phenix/charts",
  "targetRevision": "",
  "values": {
    "config": {
      "containerDiskCatalog": {
        "windows-virtio-drivers": {
          "bus": "sata",
          "displayName": "Windows VirtIO Driver",
          "image": "quay.io/kubevirt/virtio-container-disk:v1.7.0",
          "recommended": true,
          "supportedOS": [
            "windows"
          ]
        }
      },
      "http": {
        "authSecret": "secret!"
      },
      "productsConfig": {
        "blockStorage": {
          "storageClassMapping": {
            "default": "spx-storage.spx-rbd-3x"
          }
        },
        "eipDefault": {
          "externalSubnet": "external-subnet"
        },
        "natGatewayDefault": {
          "bgpSpeaker": {
            "enabled": false
          },
          "defaultRoutes": [
            {
              "cidr": "198.18.0.0/16",
              "nextHopIP": "gateway"
            }
          ],
          "externalSubnets": [
            "external-subnet"
          ]
        }
      }
    }
  },
  "wave": "10"
}
</pre>
</td>
			<td>Superphenix controller deployed on every availability-zone cluster.</td>
		</tr>
		<tr>
			<td>apps.talos-backup</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": false,
  "helm": {
    "chart": "talos-backup",
    "releaseName": "talos-backup"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "talos-backup",
  "repoURL": "oci://ghcr.io/super-phenix/charts/talos-backup",
  "targetRevision": "0.1.0"
}
</pre>
</td>
			<td>talos-backup: CronJob that periodically pushes etcd snapshots to S3 for disaster recovery.</td>
		</tr>
		<tr>
			<td>apps.talos-operator</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "enabled": true,
    "prune": true,
    "selfHeal": true
  },
  "enabled": false,
  "helm": {
    "chart": "talos-operator",
    "releaseName": "talos-operator"
  },
  "modes": [
    "Management"
  ],
  "repoURL": "https://alperencelik.github.io/helm-charts",
  "targetRevision": "0.6.1",
  "values": {
    "featureFlags": {
      "enablePxeBootStack": true
    }
  }
}
</pre>
</td>
			<td>Talos Operator: manages bare-metal Talos nodes (PXE boot, machine configuration). Disabled by default.</td>
		</tr>
		<tr>
			<td>apps.traefik</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "traefik",
    "releaseName": "traefik"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload",
    "DecoupledStorage"
  ],
  "namespace": "traefik-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "https://traefik.github.io/charts",
  "targetRevision": "41.0.1",
  "values": {
    "accessLog": {
      "enabled": true
    },
    "api": {
      "dashboard": false
    },
    "deployment": {
      "enabled": true,
      "kind": "DaemonSet",
      "terminationGracePeriodSeconds": 240
    },
    "extraObjects": [
      "apiVersion: cert-manager.io/v1\nkind: Certificate\nmetadata:\n  name: superphenix-self-signed\nspec:\n  commonName: superphenix-self-signed\n  secretName: superphenix-self-signed\n  duration: 168h\n  renewBefore: 24h\n  issuerRef:\n    name: selfsigned\n    kind: ClusterIssuer\n"
    ],
    "gateway": {
      "enabled": false
    },
    "gatewayClass": {
      "enabled": true,
      "name": "traefik"
    },
    "global": {
      "checkNewVersion": false
    },
    "hostNetwork": true,
    "ingressClass": {
      "enabled": true
    },
    "metrics": {
      "prometheus": {
        "serviceMonitor": {
          "enabled": false
        }
      }
    },
    "podSecurityContext": {
      "runAsGroup": 0,
      "runAsNonRoot": false,
      "runAsUser": 0
    },
    "ports": {
      "kaas-api-tls": {
        "expose": {
          "default": true
        },
        "exposedPort": 7444,
        "http": {
          "tls": {
            "enabled": true
          }
        },
        "port": 7444,
        "protocol": "TCP"
      },
      "kaas-https": {
        "expose": {
          "default": true
        },
        "exposedPort": 7443,
        "http": {
          "tls": {
            "enabled": true
          }
        },
        "port": 7443,
        "protocol": "TCP"
      },
      "kaas-konnectivity": {
        "expose": {
          "default": true
        },
        "exposedPort": 7442,
        "http": {
          "tls": {
            "enabled": true
          }
        },
        "port": 7442,
        "protocol": "TCP"
      },
      "metrics": {
        "exposedPort": 9101,
        "port": 9101
      },
      "web": {
        "port": 80
      },
      "websecure": {
        "port": 443,
        "transport": {
          "lifeCycle": {
            "graceTimeOut": "3m"
          },
          "respondingTimeouts": {
            "readTimeout": "1h"
          }
        }
      }
    },
    "providers": {
      "kubernetesGateway": {
        "enabled": true
      },
      "kubernetesIngressNGINX": {
        "enabled": true,
        "proxyBodySize": 104857600,
        "proxyReadTimeout": 36000,
        "proxySendTimeout": 36000,
        "watchIngressWithoutClass": true
      }
    },
    "securityContext": {
      "capabilities": {
        "add": [
          "NET_BIND_SERVICE"
        ],
        "drop": [
          "ALL"
        ]
      }
    },
    "service": {
      "type": "ClusterIP"
    },
    "tlsStore": {
      "default": {
        "defaultCertificate": {
          "secretName": "superphenix-self-signed"
        }
      }
    },
    "updateStrategy": {
      "rollingUpdate": {
        "maxSurge": 0,
        "maxUnavailable": 1
      },
      "type": "RollingUpdate"
    }
  },
  "wave": "0"
}
</pre>
</td>
			<td>Traefik: primary Ingress and Gateway API controller.</td>
		</tr>
		<tr>
			<td>apps.tuned</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": false,
  "helm": {
    "chart": "tuned",
    "releaseName": "tuned"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledStorage",
    "DecoupledWorkload"
  ],
  "namespace": "tuned-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "oci://ghcr.io/super-phenix/charts/tuned",
  "targetRevision": "0.1.0",
  "wave": "0"
}
</pre>
</td>
			<td>TuneD: node-level performance-tuning daemon (Superphenix-specific profiles). Disabled by default.</td>
		</tr>
		<tr>
			<td>apps.velero</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "velero",
    "releaseName": "velero"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "velero-system",
  "nsLabels": {
    "pod-security.kubernetes.io/enforce": "privileged"
  },
  "repoURL": "https://vmware-tanzu.github.io/helm-charts",
  "targetRevision": "12.2.4",
  "values": {
    "configuration": {
      "backupStorageLocation": [],
      "defaultItemOperationTimeout": "8h",
      "features": "EnableCSI",
      "namespace": "velero-system",
      "restoreResourcePriorities": "vpc.kubeovn.io,subnet.kubeovn.io,vpc-nat-gateway.kubeovn.io,iptables-eip.kubeovn.io,iptables-fip-rule.kubeovn.io,iptables-snat-rule.kubeovn.io,iptables-dnat-rule.kubeovn.io,switch-lb-rule.kubeovn.io,networkpolicy.networking.k8s.io,network-attachment-definition.k8s.cni.cncf.io,controllerrevision.apps,datauploads.velero.io,persistentvolume,persistentvolumeclaim,datavolume.cdi.kubevirt.io,secret,virtualmachine.kubevirt.io,cluster.cluster.x-k8s.io,kubevirtcluster.infrastructure.cluster.x-k8s.io,configmap,issuer.cert-manager.io,certificate.cert-manager.io,serviceaccount,role.rbac.authorization.k8s.io,rolebinding.rbac.authorization.k8s.io,clusterrole.rbac.authorization.k8s.io,clusterrolebinding.rbac.authorization.k8s.io,etcdmember.etcd-operator.cozystack.io,etcdcluster.etcd-operator.cozystack.io,etcdcluster.etcd.aenix.io,datastore.kamaji.clastix.io,gateway.gateway.networking.k8s.io,tlsroute.gateway.networking.k8s.io,deployment.apps,kamajicontrolplane.controlplane.cluster.x-k8s.io,kubeadmconfigtemplate.bootstrap.cluster.x-k8s.io,kubevirtmachinetemplate.infrastructure.cluster.x-k8s.io,kubeadmconfig.bootstrap.cluster.x-k8s.io,kubevirtmachine.infrastructure.cluster.x-k8s.io,machine.cluster.x-k8s.io,machineset.cluster.x-k8s.io,machinedeployment.cluster.x-k8s.io,mutatingadmissionpolicy.admissionregistration.k8s.io,mutatingadmissionpolicybinding.admissionregistration.k8s.io"
    },
    "credentials": {
      "secretContents": {
        "cloud": ""
      }
    },
    "deployNodeAgent": true,
    "extraObjects": [
      {
        "apiVersion": "v1",
        "data": {
          "node-agent-config.json": "{\n    \"loadConcurrency\": {\n        \"globalConfig\": 40\n    }\n}\n"
        },
        "kind": "ConfigMap",
        "metadata": {
          "name": "node-agent-config",
          "namespace": "velero-system"
        }
      }
    ],
    "initContainers": [
      {
        "image": "velero/velero-plugin-for-aws:v1.12.1",
        "imagePullPolicy": "IfNotPresent",
        "name": "velero-plugin-for-aws",
        "volumeMounts": [
          {
            "mountPath": "/target",
            "name": "plugins"
          }
        ]
      },
      {
        "image": "quay.io/kubevirt/kubevirt-velero-plugin:v0.8.0",
        "imagePullPolicy": "IfNotPresent",
        "name": "velero-plugin-for-kubevirt",
        "volumeMounts": [
          {
            "mountPath": "/target",
            "name": "plugins"
          }
        ]
      },
      {
        "image": "ghcr.io/super-phenix/superphenix-velero-plugin:v0.1.0",
        "imagePullPolicy": "IfNotPresent",
        "name": "velero-plugin-for-superphenix",
        "volumeMounts": [
          {
            "mountPath": "/target",
            "name": "plugins"
          }
        ]
      }
    ],
    "metrics": {
      "serviceMonitor": {
        "enabled": true
      }
    },
    "nodeAgent": {
      "extraArgs": [
        "--node-agent-configmap=node-agent-config"
      ]
    },
    "snapshotsEnabled": false
  },
  "wave": "0"
}
</pre>
</td>
			<td>Velero: cluster backup and disaster-recovery across availability zones.</td>
		</tr>
		<tr>
			<td>apps.volume-replicator</td>
			<td>object</td>
			<td><pre lang="json">
{
  "automation": {
    "cleanupOnDeletion": false,
    "enabled": true,
    "prune": true,
    "selfHeal": true,
    "syncOptions": {}
  },
  "enabled": true,
  "helm": {
    "chart": "volume-replicator",
    "releaseName": "volume-replicator"
  },
  "modes": [
    "Hyperconverged",
    "DecoupledWorkload"
  ],
  "namespace": "volume-replicator",
  "repoURL": "ghcr.io/super-phenix/helm-charts",
  "targetRevision": "0.5.1",
  "values": {
    "exclusionRegex": "^prime-.*$|^tmp-.*$"
  }
}
</pre>
</td>
			<td>volume-replicator: Kubernetes controller that automates RBD mirroring between Ceph clusters (disaster-recovery).</td>
		</tr>
		<tr>
			<td>argocd</td>
			<td>object</td>
			<td><pre lang="json">
{
  "appVersion": "argoproj.io/v1alpha1",
  "namespace": "superphenix-system",
  "project": "default"
}
</pre>
</td>
			<td>Argo CD application parameters shared by every generated Application.</td>
		</tr>
		<tr>
			<td>argocd.appVersion</td>
			<td>string</td>
			<td><pre lang="json">
"argoproj.io/v1alpha1"
</pre>
</td>
			<td>Argo CD API version to use when generating Application resources.</td>
		</tr>
		<tr>
			<td>argocd.namespace</td>
			<td>string</td>
			<td><pre lang="json">
"superphenix-system"
</pre>
</td>
			<td>Namespace in which Argo CD Applications are created.</td>
		</tr>
		<tr>
			<td>argocd.project</td>
			<td>string</td>
			<td><pre lang="json">
"default"
</pre>
</td>
			<td>Argo CD project the generated Applications belong to.</td>
		</tr>
		<tr>
			<td>cleanupOnDeletion</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Add the Argo CD `resources-finalizer` to every Application so that resources are cascade-deleted when the Application is removed. Overrides any per-application `automation.cleanupOnDeletion` setting.</td>
		</tr>
		<tr>
			<td>cluster</td>
			<td>object</td>
			<td><pre lang="json">
{
  "availabilityZone": "",
  "deploymentTopology": "",
  "local": true,
  "name": "in-cluster",
  "region": "",
  "type": ""
}
</pre>
</td>
			<td>Cluster on which the applications should be deployed. The pair (`deploymentTopology`, `type`) determines the "effective mode" used to filter the `apps` entries (see the `apps.*.modes` field).</td>
		</tr>
		<tr>
			<td>cluster.availabilityZone</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Availability zone the cluster belongs to (informational).</td>
		</tr>
		<tr>
			<td>cluster.deploymentTopology</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Deployment topology. One of: "Hyperconverged", "Decoupled".</td>
		</tr>
		<tr>
			<td>cluster.local</td>
			<td>bool</td>
			<td><pre lang="json">
true
</pre>
</td>
			<td>Whether the cluster is the local cluster on which the operator is deployed. When true, the Applications are deployed to "in-cluster" instead of a remote cluster.</td>
		</tr>
		<tr>
			<td>cluster.name</td>
			<td>string</td>
			<td><pre lang="json">
"in-cluster"
</pre>
</td>
			<td>Name of the target cluster.</td>
		</tr>
		<tr>
			<td>cluster.region</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Geographical region the cluster belongs to (informational).</td>
		</tr>
		<tr>
			<td>cluster.type</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Cluster role. One of: "Storage", "Workload", "Management".</td>
		</tr>
		<tr>
			<td>disableAll</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Disable all applications, overriding any per-application `enabled` setting.</td>
		</tr>
		<tr>
			<td>forceManual</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Force manual sync for all applications, overriding any per-application `automation.enabled` setting. Useful when troubleshooting or during upgrades.</td>
		</tr>
	</tbody>
</table>

----------------------------------------------
Autogenerated from chart metadata using [helm-docs v1.14.2](https://github.com/norwoodj/helm-docs/releases/v1.14.2)
