#!/bin/sh
# StorageClass parameters are immutable. RBD StorageClasses created before the
# controller-publish CSI Secret was added cannot be updated in place, so this
# script deletes them and lets Argo CD recreate them from their desired state.
#
# A StorageClass is deleted only when ALL of these hold:
#   - its provisioner is $RBD_PROVISIONER (Rook's RBD CSI driver);
#   - it references a provisioner Secret but no controller-publish Secret;
#   - it is tracked by Argo CD (tracking annotation or instance label), so its
#     owning Application recreates it (this sync for our own classes, self-heal
#     for classes owned by other Applications). Unmanaged classes are only reported.
# PVCs and PVs are never touched.
set -eu

: "${RBD_PROVISIONER:?RBD_PROVISIONER must be set}"

jsonpath='jsonpath={range .items[*]}{.metadata.name}{"|"}{.metadata.uid}{"|"}{.metadata.resourceVersion}{"|"}{.provisioner}{"|"}{.parameters.csi\.storage\.k8s\.io/provisioner-secret-name}{"|"}{.parameters.csi\.storage\.k8s\.io/controller-publish-secret-name}{"|"}{.parameters.csi\.storage\.k8s\.io/controller-publish-secret-namespace}{"|"}{.metadata.annotations.argocd\.argoproj\.io/tracking-id}{"|"}{.metadata.labels.app\.kubernetes\.io/instance}{"\n"}{end}'

# Fail the sync (set -e) if the API cannot be listed.
classes="$(kubectl get storageclasses -o "$jsonpath")"

while IFS='|' read -r name uid resource_version provisioner provisioner_secret publish_secret publish_namespace tracking_id instance; do
    [ -n "$name" ] || continue
    [ "$provisioner" = "$RBD_PROVISIONER" ] || continue

    if [ -z "$provisioner_secret" ] || { [ -n "$publish_secret" ] && [ -n "$publish_namespace" ]; }; then
        printf 'StorageClass %s is up to date.\n' "$name"
        continue
    fi

    if [ -z "$tracking_id" ] && [ -z "$instance" ]; then
        printf 'StorageClass %s lacks the controller-publish Secret but is not managed by Argo CD; leaving it unchanged.\n' "$name" >&2
        continue
    fi

    if [ -z "$uid" ] || [ -z "$resource_version" ]; then
        printf 'StorageClass %s is missing deletion preconditions; refusing to delete it.\n' "$name" >&2
        exit 1
    fi

    printf 'Deleting StorageClass %s (missing controller-publish Secret) so Argo CD recreates it.\n' "$name"
    # kubectl has no --preconditions flag: send DeleteOptions on a raw DELETE so the
    # API server refuses if the object changed since it was evaluated.
    printf '{"kind":"DeleteOptions","apiVersion":"v1","preconditions":{"uid":"%s","resourceVersion":"%s"}}' "$uid" "$resource_version" \
        | kubectl delete --raw "/apis/storage.k8s.io/v1/storageclasses/$name" -f -
done <<EOF
$classes
EOF
