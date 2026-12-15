# sfs-gitops

![Version: 0.2.0](https://img.shields.io/badge/Version-0.2.0-informational?style=flat-square)

Deploys the resources a Superphenix project declares in its values repository, one Argo CD Application per resource

The Superphenix operator deploys this chart for every Project with a values repository: the files of
the repository (`**/*.yaml` and `**/*.yml`) are its values. It deploys one Argo CD Application per
resource (one per availability zone for `iaas`), rendering the chart of the product.

| Template | Role |
|---|---|
| `applications.yaml` | Deploys the resources: in each zone, an Application per resource located there, or per zone |
| `_application.tpl` | Renders an Application: chart, values of the platform and of the values repository, settings |
| `_validate.tpl` | Checks the platform values, the products and the resources, with a message per error |

## Values repository

Each top-level key is a product. Resources are keyed by their local ID, a lowercase RFC 1123 label
that must not be a UUID (UUIDs identify the resources created through the Superphenix API), and
select their availability zone with `location`: the short name of a zone of the project.

```yaml
kubernetes:          # sfs-kaas, each value as under `.clusters`
  my-cluster:
    name: my-cluster
    location: fr01-agc01
    kubeVersion: v1.35.5
    workers: {...}
backups:             # sfs-baas, each value as under `.backups`
  nightly:
    location: fr01-agc01
    type: VM
    scheduled: true
    schedule: "0 2 */1 * *"
    retention: {expiryTime: 168}
iaas:                # sfs-iaas values, deployed in every zone of the project
  vms:
    my-vm:
      location: fr01-agc01
      ...
```

The versions, the charts of the products and the products available in each zone come from the
platform: the render fails on a version, a zone or a product it does not offer.

## Platform values

`superphenix` holds the organization, the project, its availability zones and, in each zone, its
enforced values and the chart, versions, enforced values and protected keys of the products offered
there. The operator builds it from its GitOps platform configuration (the `config.gitops.platform`
value of the superphenix-operator chart), and sets it in the Application's `valuesObject`, which
takes precedence over the values repository. Everything this chart reads in it is a scalar or inside a list (`availabilityZones`),
which a values file cannot extend: keep it that way when adding platform values.

Each child Application receives the user values in `values` and the values the platform sets in
`valuesObject`, which takes precedence: the IDs and names of the organization and project,
`location` and `gitops`, over the enforced values of the zone (e.g. its storage class mapping), over
those of the product. These keys, and the product's protected keys, are first removed from the user values,
so that the values repository cannot extend the maps either.

## Adding a product

Add an entry to `products` in `values.yaml`, and offer the product in the platform configuration of
the operator (`config.gitops.platform.products`): its chart, enforced values and protected keys. The
template does not change.

```yaml
products:
  postgres:
    prefix: pg                 # Applications are named pg-<effective ID>
    scope: resource            # one Application per resource (or availabilityZone: one per zone)
    valuesKey: databases       # the chart receives the resource under databases.<local ID>
    versionKey: version        # optional: field selecting the version among those offered
    application:               # optional: syncPolicy, ignoreDifferences, revisionHistoryLimit, info
      ignoreDifferences: []
```

Since `products` and `application` are values, the values repository can override them: they only
describe how resources map to Applications. The chart, destination and Argo CD project of the
Applications, and the values the platform enforces, come from `superphenix`.

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| application | object | `{"revisionHistoryLimit":3,"syncPolicy":{"syncOptions":["ApplyOutOfSyncOnly=true","RespectIgnoreDifferences=true","CreateNamespace=false"]}}` | Application settings of every product: syncPolicy, ignoreDifferences, revisionHistoryLimit and info. The other fields of the Applications come from the platform. The Applications are not synced automatically: the users of the project sync them, and prune what was removed from the values repository, in Argo CD. |
| products | object | kubernetes, backups and iaas | Products the chart deploys, keyed by their key in the values repository. Adding a product is adding an entry here and offering it in the platform configuration of the Superphenix operator, which gives its chart and the values the platform enforces. An entry only describes how resources map to Applications: the values repository can override it, the chart, destination and Argo CD project of the Applications never come from it. |
| products.kubernetes.application | object | `{"ignoreDifferences":[{"group":"batch","jsonPointers":["/metadata/labels/app.kubernetes.io~1version","/metadata/labels/helm.sh~1chart","/metadata/labels/superphenix.net~1gitops","/spec"],"kind":"Job"},{"group":"infrastructure.cluster.x-k8s.io","jsonPointers":["/metadata/labels/app.kubernetes.io~1version","/metadata/labels/helm.sh~1chart","/metadata/labels/superphenix.net~1gitops","/spec"],"kind":"KubevirtMachineTemplate"}]}` | Application settings of the product, merged over `application` |
| products.kubernetes.prefix | string | `"kaas"` | Prefix of the Application names: <prefix>-<effective ID>, or <prefix>-<zone> per zone |
| products.kubernetes.scope | string | `"resource"` | `resource`: an Application per resource, the chart receiving it under `valuesKey`. `availabilityZone`: an Application per zone, the chart receiving the whole product values. |
| products.kubernetes.valuesKey | string | `"clusters"` | Chart value holding the resources, keyed by local ID |
| products.kubernetes.versionKey | string | `"kubeVersion"` | Field of a resource holding its version, among the versions the platform offers |
| superphenix | object | set by the Superphenix operator | Platform values, set by the Superphenix operator from its GitOps platform configuration, in the Application's valuesObject which takes precedence over the values repository. Everything the chart reads in it is a scalar or inside a list, which a values file cannot extend: keep it that way. |
