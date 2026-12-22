# Cinder CSI volume provisioner

Deploys a Cinder csi provisioner to your cluster, with the appropriate storageClass.

## How To install
- Enable deployment of storageclasses using `storageClass.enabled`
- Tag the retain or delete class as default class using `storageClass.delete.isDefault` in your value yaml
- Set `storageClass.<reclaim-policy>.allowVolumeExpansion` to `true` or `false`
- Set `storageClass.<reclaim-policy>.parameters` to add parameters (e.g. `availability` or `type`) to the storageclass

First add the repo:

    helm repo add cpo https://kubernetes.github.io/cloud-provider-openstack
    helm repo update

If you are using Helm v3:

    helm install cinder-csi cpo/openstack-cinder-csi

If you are using Helm v2:

    helm install --name cinder-csi cpo/openstack-cinder-csi

## Multiple clouds

For a single cloud, the chart continues to render one node DaemonSet using
`csi.plugin.nodePlugin`. To render a node DaemonSet per cloud, set
`csi.plugin.nodePlugins`; each named entry inherits the `nodePlugin` defaults
and can override its node selector and driver arguments:

```yaml
csi:
  plugin:
    nodePlugins:
      - name: region-one
        nodeSelector:
          topology.kubernetes.io/region: region-one
        extraArgs: |-
          - --cloud-name=region-one
          - --additional-topology
          - topology.kubernetes.io/region=region-one
      - name: region-two
        nodeSelector:
          topology.kubernetes.io/region: region-two
        extraArgs: |-
          - --cloud-name=region-two
          - --additional-topology
          - topology.kubernetes.io/region=region-two
    controllerPlugin:
      extraArgs: |-
        - --cloud-name=region-one
        - --cloud-name=region-two
```

Each node must match at most one entry's scheduling rules. Configure the
cloud-config sections, per-cloud StorageClass secrets/topologies, and any
additional secret RBAC as described in the
[multi-region guide](../../docs/cinder-csi-plugin/multi-region-clouds.md).
