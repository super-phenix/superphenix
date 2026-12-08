# SFS-DBAAS-POSTGRESQL

![Version: 0.0.0](https://img.shields.io/badge/Version-0.0.0-informational?style=flat-square)

This Helm Chart is used by the self-service ArgoCDs of Superphénix to create PostgreSQL databases.

Each entry of `.databases` whose `.location` matches the chart's `location` creates a [CloudNative-PG](https://cloudnative-pg.io/) cluster in the project's namespace. Entries for other AZs render nothing.

### Resource names

Resources have a unique ID (the key under `.databases`) and a name.

Names don't have to be unique. Use them as tags to filter and find resources.

To set a name on a resource, use the `.name` value.

> [!note]
> Names **must** begin and end with a letter or number, and may contain letters, numbers, hyphens, dots, and underscores, up to 63 characters each.

### Setting a resource location

Each resource lives in one AZ (*availability zone*), identified by a unique code. Set that code in the `.location` value of the resource.

### Network access

Instances run on the IPv6-only `system-services` subnet of the `superphenix-system` chart instead of `ovn-default`. Security groups don't apply to them. The chart's policy lets in the database's proxies, its other instances and the CloudNative-PG operator, and lets the instances reach only each other, the cluster DNS and the Kubernetes API servers. The cluster must be dual-stack with IPv6 listed first, so that the instances reach the Kubernetes API.

Clients on the subnet set in `.subnet` reach the instances through HAProxy pods on that subnet, behind the virtual IP `.loadBalancer.vip` from `198.18.0.0/16`. The load balancer is pinned to `.subnet` and its VPC `.vpc`.

The proxies reach the cluster DNS and the CloudNative-PG services over IPv6, through a second interface on `system-services`. On that network, the `system-network` ClusterNetworkPolicy of the `superphenix-system` chart only lets them reach the instances and the DNS. It is evaluated before security groups, so security groups targeting the proxies can't open the rest of the cluster to them. Port security keeps the proxies from routing between the two networks. Clients can use IPv4.

Port 5432 reaches the primary instance, including after a failover, 5433 the replicas (with more than one instance) and 5434 any instance. CloudNative-PG manages one IPv6 service per exposed port, replacing its default `ro` and `r` services.

To expose the database outside of the VPC, set `.externalAccess` to `true`. The chart creates an Elastic IP on the NAT gateway of `.subnet` and one DNAT to the VIP per port of the load balancer. Security groups targeting the proxies still decide which clients get through.

### Updating a database

The following values can be changed on an existing database:

| Value | Effect |
|-------|--------|
| `.instances` | Adds or removes replicas |
| `.storage` | Grows the data volume of each instance, it cannot be shrunk |
| `.cpu`, `.memory` | Rolling restart of the instances, the primary last |
| `.maxConnections` | Rolling restart of the instances and the proxies |
| `.version` | Rolling update to another minor version of the same major version |
| `.externalAccess` | Creates or deletes the Elastic IP and its DNAT |

> [!note]
> The chart doesn't compare `.storage` with the current volume size. If you lower it, the CloudNative-PG webhook rejects the cluster update and the ArgoCD sync fails.

### Backups

Databases are backed up by `sfs-baas` backups of type `All`: the CloudNative-PG cluster, its volumes and secrets, the proxies and the network resources. Backups of type `VM` don't restore them.

---

## Values

<h3>Organization parameters</h3>
<table>
	<thead>
		<th>Key</th>
		<th>Type</th>
		<th>Default</th>
		<th>Description</th>
	</thead>
	<tbody>
		<tr>
			<td>externalSubnet</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>Subnet the Elastic IPs of the databases with external access are picked from. The subnet is specified for the current AZ. This parameter cannot be overriden by the user.</td>
		</tr>
		<tr>
			<td>gitops</td>
			<td>bool</td>
			<td><pre lang="json">
false
</pre>
</td>
			<td>Whether this chart is deployed through GitOps or not. This parameter cannot be overriden by the user.</td>
		</tr>
		<tr>
			<td>location</td>
			<td>string</td>
			<td><pre lang="json">
""
</pre>
</td>
			<td>AZ in which we're deploying this chart. This parameter cannot be overriden by the user.</td>
		</tr>
		<tr>
			<td>organizationID</td>
			<td>string</td>
			<td><pre lang="json">
"00000000-0000-0000-0000-000000000000"
</pre>
</td>
			<td>Superphenix organization to which this project belongs, must be a generated UUIDv4. This ID must come from the SPX API, this parameter cannot be overriden by the user.</td>
		</tr>
		<tr>
			<td>organizationName</td>
			<td>string</td>
			<td><pre lang="json">
"null"
</pre>
</td>
			<td>Superphenix organization's friendly name. This parameter cannot be overriden by the user.</td>
		</tr>
		<tr>
			<td>projectID</td>
			<td>string</td>
			<td><pre lang="json">
"00000000-0000-0000-0000-000000000000"
</pre>
</td>
			<td>Superphenix project to which this project belongs, must be a project within the organization, must be a generated UUIDv4. This ID must come from the SPX API, this parameter cannot be overriden by the user.</td>
		</tr>
		<tr>
			<td>projectName</td>
			<td>string</td>
			<td><pre lang="json">
"null"
</pre>
</td>
			<td>Superphenix project's friendly name. This parameter cannot be overriden by the user.</td>
		</tr>
		<tr>
			<td>storageClassMapping</td>
			<td>object</td>
			<td><pre lang="json">
{}
</pre>
</td>
			<td>Mapping between user-friendly names of storage classes and their real names. The mapping is specified for the current AZ, meaning that each AZ can have a different mapping. This parameter cannot be overriden by the user.</td>
		</tr>
	</tbody>
</table>

<h3>Other Values</h3>
<table>
	<thead>
		<th>Key</th>
		<th>Type</th>
		<th>Default</th>
		<th>Description</th>
	</thead>
	<tbody>
	<tr>
		<td>databases</td>
		<td>object</td>
		<td><pre lang="">
{}
</pre>
</td>
		<td>Defines PostgreSQL databases. One database per key, see values.yaml for the syntax.</td>
	</tr>
	</tbody>
</table>

