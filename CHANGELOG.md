# Changelog

## Unreleased

### Fixed

- RBD StorageClasses now reference a `controller-publish` CSI Secret, so volumes can be unpublished (unmounted) correctly.
- StorageClass parameters are immutable, so the change above cannot be applied in place. `spx-rook-connection` now runs an Argo CD PreSync Job (`storageClassMigration`) before each sync. It deletes an RBD StorageClass that references a provisioner Secret but no controller-publish Secret, so the same sync recreates it, but only if the class is rendered by this chart and Argo CD's tracking annotations (`tracking-id` naming this Application and this exact class, matching `installation-id`) prove this Application owns it. The `app.kubernetes.io/instance` label is never trusted. Classes owned by other Applications or unmanaged ones are left unchanged. Deletes use UID/resourceVersion preconditions, deletion RBAC is limited to the chart's class names, and API errors fail the sync.
- RBD StorageClasses now map images with `krbd:rxbounce,noshare` (one RADOS client per image instead of one shared per node). The `storageClassMigration` Job also recreates classes whose `mapOptions` differ from the chart's (same ownership checks as above). Existing PVs keep the map options they were provisioned with.
- The migration never deletes PVCs or PVs. Existing PVs keep the Secret references they were provisioned with. New volumes cannot be provisioned while a class is being recreated.

### Breaking change

- The storage classes have a new parameter. They'll be recreated by a job to update them. Check your ArgoCD syncs to ensure the classes are ok.
- The local storage class for hyperconverged/decoupled storage clusters need to be deleted before letting ArgoCD run the sync, or they'll end up in error.