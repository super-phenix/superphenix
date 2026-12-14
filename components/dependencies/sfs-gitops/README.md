# sfs-gitops

![Version: 0.2.0](https://img.shields.io/badge/Version-0.2.0-informational?style=flat-square)

Deploys the resources a Superphenix project declares in its values repository, one Argo CD Application per resource

The Superphenix operator deploys this chart for every Project with a values repository: the files of
the repository (`**/*.yaml` and `**/*.yml`) are its values. It deploys one Argo CD Application per
resource (one per availability zone for `iaas`), rendering the chart of the product.

## Values repository

Each top-level key is a product. Resources are keyed by their local ID, a lowercase RFC 1123 label
that must not be a UUID (UUIDs identify the resources created through the Superphenix API), and
select their availability zone with `location`: the code of a zone of the project, as in the console.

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

The Kubernetes versions, the charts of the products and the products available in each zone come
from Superphenix: the render fails on a version, a zone or a product it does not offer.

## Platform values

`spx` holds the organization, the project, its availability zones and the charts and enforced values
of the products, as computed by the Superphenix API. The operator sets it as a Helm parameter, which
takes precedence over the values repository, and, being a single base64-encoded string, cannot be
extended from it. The values every product receives from the platform (IDs and names of the
organization and project, `location`, `gitops`, storage class and device mappings) are passed to the
Applications in `valuesObject`, which takes precedence over the values of the resource; for `iaas`,
the platform keys of the values (`quota`, `bgpSpeaker`, `mtu`, `mtuAutodetection`, `global`) are
also removed.

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| backups | object | `{}` | Backups, deployed with sfs-baas. Each key is the local ID of a backup, its value the backup as sfs-baas expects it under `.backups`. |
| iaas | object | `{}` | IaaS resources (VPCs, subnets, VMs, disks...), deployed with sfs-iaas in every availability zone of the project. Its value is passed to sfs-iaas as is, each resource selecting its zone with `location`. |
| kubernetes | object | `{}` | Kubernetes clusters, deployed with sfs-kaas. Each key is the local ID of a cluster, its value the cluster as sfs-kaas expects it under `.clusters`. |
| spx | string | set by the Superphenix operator | Platform values (organization, project, availability zones and the charts of each product), set by the Superphenix operator as a base64-encoded JSON string. Being a single string, it can be neither overridden nor extended from the values repository. |
