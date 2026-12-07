#!/bin/sh
# StorageClass parameters are immutable. Outdated RBD StorageClasses (created
# before the controller-publish CSI Secret was added, or with mapOptions other
# than $EXPECTED_MAP_OPTIONS) cannot be updated in place, so this script deletes
# them and lets the Argo CD sync that follows recreate them.
#
# A StorageClass is deleted only when ALL of these hold:
#   - it is part of this Application's desired resources ($DESIRED_STORAGE_CLASSES,
#     the RBD StorageClasses rendered by this chart), so this sync recreates it;
#   - Argo CD's annotation tracking proves this Application owns it: its tracking-id
#     names this Application and this exact StorageClass, and its installation-id
#     matches this Job's. The Application is identified from the tracking metadata
#     Argo CD stamps on this Job. Labels (app.kubernetes.io/instance) are never
#     trusted, since any chart or user can set them;
#   - its provisioner is $RBD_PROVISIONER (Rook's RBD CSI driver);
#   - it references a provisioner Secret, and either no controller-publish Secret
#     or mapOptions different from $EXPECTED_MAP_OPTIONS.
# Anything else is left unchanged. PVCs and PVs are never touched.
set -eu

: "${RBD_PROVISIONER:?RBD_PROVISIONER must be set}"
: "${JOB_NAME:?JOB_NAME must be set}"
: "${JOB_NAMESPACE:?JOB_NAMESPACE must be set}"
: "${EXPECTED_MAP_OPTIONS:?EXPECTED_MAP_OPTIONS must be set}"
DESIRED_STORAGE_CLASSES="${DESIRED_STORAGE_CLASSES:-}"

# --- Identify the Application running this hook from Argo CD's own tracking metadata.
own="$(kubectl get job "$JOB_NAME" -n "$JOB_NAMESPACE" -o 'jsonpath={.metadata.annotations.argocd\.argoproj\.io/tracking-id}{"|"}{.metadata.annotations.argocd\.argoproj\.io/installation-id}')"
IFS='|' read -r own_tracking_id own_installation_id <<EOF
$own
EOF

if [ -z "$own_tracking_id" ]; then
    printf 'This Job has no Argo CD tracking-id annotation (not synced by Argo CD, or not using annotation tracking); leaving every StorageClass unchanged.\n' >&2
    exit 0
fi

app="${own_tracking_id%%:*}"
if [ -z "$app" ] || [ "$own_tracking_id" != "$app:batch/Job:$JOB_NAMESPACE/$JOB_NAME" ]; then
    printf 'Unexpected tracking-id %s on this Job; leaving every StorageClass unchanged.\n' "$own_tracking_id" >&2
    exit 0
fi
printf 'Running for Argo CD Application %s.\n' "$app"

jsonpath='jsonpath={range .items[*]}{.metadata.name}{"|"}{.metadata.uid}{"|"}{.metadata.resourceVersion}{"|"}{.provisioner}{"|"}{.parameters.csi\.storage\.k8s\.io/provisioner-secret-name}{"|"}{.parameters.csi\.storage\.k8s\.io/controller-publish-secret-name}{"|"}{.parameters.csi\.storage\.k8s\.io/controller-publish-secret-namespace}{"|"}{.parameters.mapOptions}{"|"}{.metadata.annotations.argocd\.argoproj\.io/tracking-id}{"|"}{.metadata.annotations.argocd\.argoproj\.io/installation-id}{"\n"}{end}'

# Fail the sync (set -e) if the API cannot be listed.
classes="$(kubectl get storageclasses -o "$jsonpath")"

while IFS='|' read -r name uid resource_version provisioner provisioner_secret publish_secret publish_namespace map_options tracking_id installation_id; do
    [ -n "$name" ] || continue
    [ "$provisioner" = "$RBD_PROVISIONER" ] || continue

    # Classes without a provisioner Secret were not rendered by this chart's template.
    if [ -z "$provisioner_secret" ]; then
        printf 'StorageClass %s has no provisioner Secret; leaving it unchanged.\n' "$name"
        continue
    fi

    reasons=""
    if [ -z "$publish_secret" ] || [ -z "$publish_namespace" ]; then
        reasons="missing controller-publish Secret"
    fi
    if [ "$map_options" != "$EXPECTED_MAP_OPTIONS" ]; then
        reasons="${reasons:+$reasons, }mapOptions \"$map_options\" instead of \"$EXPECTED_MAP_OPTIONS\""
    fi
    if [ -z "$reasons" ]; then
        printf 'StorageClass %s is up to date.\n' "$name"
        continue
    fi

    if ! printf '%s\n' "$DESIRED_STORAGE_CLASSES" | grep -Fxq -- "$name"; then
        printf 'StorageClass %s is outdated (%s) but is not rendered by this Application; leaving it unchanged.\n' "$name" "$reasons" >&2
        continue
    fi

    # Argo CD may use an empty namespace or its destination namespace. The Job
    # namespace need not be the destination, so accept any valid namespace label.
    tracked=false
    case "$tracking_id" in
        "$app:storage.k8s.io/StorageClass:"*"/$name")
            namespace="${tracking_id#"$app:storage.k8s.io/StorageClass:"}"
            namespace="${namespace%"/$name"}"
            case "$namespace" in
                *[!a-z0-9-]*|-*|*-) ;;
                *) if [ "${#namespace}" -le 63 ]; then tracked=true; fi ;;
            esac
            ;;
    esac
    if [ "$tracked" != true ] || [ "$installation_id" != "$own_installation_id" ]; then
        printf 'StorageClass %s is outdated (%s) but is not tracked by Application %s (tracking-id "%s", installation-id "%s"); leaving it unchanged.\n' \
            "$name" "$reasons" "$app" "$tracking_id" "$installation_id" >&2
        continue
    fi

    if [ -z "$uid" ] || [ -z "$resource_version" ]; then
        printf 'StorageClass %s is missing deletion preconditions; refusing to delete it.\n' "$name" >&2
        exit 1
    fi

    printf 'Deleting StorageClass %s (%s) so Application %s recreates it.\n' "$name" "$reasons" "$app"
    # kubectl has no --preconditions flag: send DeleteOptions on a raw DELETE so the
    # API server refuses if the object changed since it was evaluated.
    printf '{"kind":"DeleteOptions","apiVersion":"v1","preconditions":{"uid":"%s","resourceVersion":"%s"}}' "$uid" "$resource_version" \
        | kubectl delete --raw "/apis/storage.k8s.io/v1/storageclasses/$name" -f -
done <<EOF
$classes
EOF
