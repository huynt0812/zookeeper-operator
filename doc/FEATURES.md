# Zookeeper Operator Features

This document provides a comprehensive overview of all features provided by the Zookeeper Operator.

## Table of Contents

- [Core Capabilities](#core-capabilities)
- [Cluster Management](#cluster-management)
- [Storage Options](#storage-options)
- [Configuration Management](#configuration-management)
- [Networking & Services](#networking--services)
- [Upgrades & Rolling Updates](#upgrades--rolling-updates)
- [Backup & Restore](#backup--restore)
- [Monitoring & Health Checks](#monitoring--health-checks)
- [Pod Configuration](#pod-configuration)
- [Security](#security)
- [High Availability](#high-availability)

---

## Core Capabilities

| Feature | Description |
|---------|-------------|
| **Kubernetes Native** | Built with [Operator Framework](https://github.com/operator-framework/operator-sdk) |
| **CRD-based Management** | Manages clusters via `ZookeeperCluster` custom resource (API v1beta1) |
| **Zookeeper Version** | Runs Zookeeper 3.9.3 with dynamic reconfiguration |
| **Multi-namespace Support** | Can watch single or multiple namespaces via `WATCH_NAMESPACE` |
| **Helm Charts** | Official charts available at [charts.pravega.io](https://charts.pravega.io/) |

---

## Cluster Management

### Scaling

- **Horizontal Scaling**: Scale from 1 to 7 nodes by modifying `spec.replicas`
- **Dynamic Reconfiguration**: Uses Zookeeper's native dynamic reconfiguration for membership changes
- **Ordered Deployment**: Uses StatefulSet with `OrderedReady` pod management policy

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperCluster
metadata:
  name: zookeeper
spec:
  replicas: 3  # Scale by changing this value (1-7)
```

### Rolling Restart

Trigger a manual rolling restart without changing the image version:

```yaml
spec:
  triggerRollingRestart: true
```

### Pod Disruption Budget

Automatic PDB creation to protect cluster availability during voluntary disruptions:

```yaml
spec:
  maxUnavailableReplicas: 1  # Default: 1
```

---

## Storage Options

The operator supports two mutually exclusive storage types:

### Persistent Storage (Default)

- Uses PersistentVolumeClaims (PVCs)
- Data survives pod restarts
- Configurable volume size and StorageClass

```yaml
spec:
  storageType: persistence  # Default
  persistence:
    reclaimPolicy: Delete   # Delete or Retain
    spec:
      storageClassName: "standard"
      resources:
        requests:
          storage: 20Gi
```

**Reclaim Policies:**
- `Delete`: PVCs are automatically deleted when the cluster is removed
- `Retain`: PVCs are kept for manual cleanup

### Ephemeral Storage

- Uses EmptyDir volumes
- Data is lost on pod restart
- Suitable for development/testing

```yaml
spec:
  storageType: ephemeral
  ephemeral:
    emptydirvolumesource:
      medium: ""
      sizeLimit: 20Gi
```

> **Warning**: With ephemeral storage, the cluster may not recover if more than quorum nodes restart simultaneously.

---

## Configuration Management

### Zookeeper Configuration Parameters

All standard Zookeeper parameters are configurable:

| Parameter | Default | Description |
|-----------|---------|-------------|
| `initLimit` | 10 | Ticks for followers to connect to leader |
| `tickTime` | 2000 | Basic time unit (milliseconds) |
| `syncLimit` | 2 | Ticks for followers to sync with leader |
| `globalOutstandingLimit` | 1000 | Maximum outstanding requests |
| `preAllocSize` | 65536 | Transaction log pre-allocation (KB) |
| `snapCount` | 10000 | Transactions between snapshots |
| `commitLogCount` | 500 | Committed requests in memory |
| `snapSizeLimitInKb` | 4194304 | Maximum snapshot size (KB) |
| `maxCnxns` | 0 | Total concurrent connections (0=unlimited) |
| `maxClientCnxns` | 60 | Per-client concurrent connections |
| `minSessionTimeout` | 4000 | Minimum client session timeout (ms) |
| `maxSessionTimeout` | 40000 | Maximum client session timeout (ms) |
| `autoPurgeSnapRetainCount` | 3 | Snapshots to retain |
| `autoPurgePurgeInterval` | 1 | Autopurge interval (hours) |
| `quorumListenOnAllIPs` | false | Listen on all IPs for quorum |

```yaml
spec:
  config:
    initLimit: 10
    tickTime: 2000
    syncLimit: 5
    maxClientCnxns: 100
    additionalConfig:
      custom.property: "value"
```

---

## Networking & Services

### Services Created

The operator automatically creates three services:

| Service | Type | Purpose | Default Port |
|---------|------|---------|--------------|
| `[name]-client` | ClusterIP | Client connections | 2181 |
| `[name]-headless` | Headless | Pod discovery & peer communication | 2181, 2888, 3888, 7000, 8080 |
| `[name]-admin-server` | ClusterIP/LoadBalancer | HTTP admin interface | 8080 |

### Port Configuration

All ports are customizable:

```yaml
spec:
  ports:
    - containerPort: 2181
      name: client
    - containerPort: 2888
      name: quorum
    - containerPort: 3888
      name: leader-election
    - containerPort: 7000
      name: metrics
    - containerPort: 8080
      name: admin-server
```

### External Access

Expose the admin server externally:

```yaml
spec:
  adminServerService:
    external: true  # Creates LoadBalancer service
    annotations:
      service.beta.kubernetes.io/aws-load-balancer-type: "nlb"
```

### Istio Support

For Istio service mesh compatibility:

```yaml
spec:
  config:
    quorumListenOnAllIPs: true
```

---

## Upgrades & Rolling Updates

### Version Upgrades

Update Zookeeper version by changing the image tag:

```yaml
spec:
  image:
    repository: pravega/zookeeper
    tag: 0.2.15
    pullPolicy: IfNotPresent
```

### Upgrade Status Tracking

Monitor upgrade progress via cluster status:

```bash
kubectl get zk
# Shows: VERSION, DESIRED VERSION, READY REPLICAS

kubectl describe zk
# Shows: Upgrading condition (True/False)
```

**Cluster Conditions:**
- `PodsReady`: All pods are ready
- `Upgrading`: Upgrade in progress
- `Error`: Error occurred (e.g., UpgradeFailed)

---

## Backup & Restore

The operator provides backup and restore capabilities using S3-compatible storage.

### Backup Features

- **One-time Backup**: Trigger immediate backups on demand
- **Scheduled Backup**: Configure cron-based scheduled backups
- **S3 Storage**: Store backups in AWS S3 or S3-compatible storage (MinIO)
- **Retention Policy**: Automatically manage backup retention
- **Backup Verification**: SHA256 checksum verification

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperBackup
metadata:
  name: zk-backup
spec:
  clusterName: zookeeper
  schedule: "0 */6 * * *"  # Every 6 hours
  storage:
    type: s3
    s3:
      bucket: my-zookeeper-backups
      region: us-west-2
      secretRef:
        name: s3-credentials
  retention: 10
```

### Restore Features

- **Point-in-time Restore**: Restore from any available backup
- **Cross-cluster Restore**: Restore to a different cluster
- **Latest Backup**: Automatically select the latest backup if not specified

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperRestore
metadata:
  name: zk-restore
spec:
  clusterName: zookeeper
  backupRef: zk-backup
  storage:
    type: s3
    s3:
      bucket: my-zookeeper-backups
      region: us-west-2
      secretRef:
        name: s3-credentials
```

For detailed backup/restore documentation, see [Backup and Restore Guide](backup-restore.md).

---

## Monitoring & Health Checks

### Prometheus Metrics

Built-in Prometheus metrics support:

- Metrics port: 7000
- JVM metrics exported automatically
- Operator metrics endpoint: `127.0.0.1:6000`

### Health Probes

Fully configurable readiness and liveness probes:

```yaml
spec:
  probes:
    readinessProbe:
      initialDelaySeconds: 10
      periodSeconds: 10
      failureThreshold: 3
      successThreshold: 1
      timeoutSeconds: 10
    livenessProbe:
      initialDelaySeconds: 10
      periodSeconds: 10
      failureThreshold: 3
      timeoutSeconds: 10
```

### Admin Server Commands

HTTP interface for monitoring at `/commands/<command>`:

```
/commands/stats          # Server statistics
/commands/connections    # Current connections
/commands/watches        # Watch information
/commands/monitor        # Monitoring data
/commands/ruok           # Health check
/commands/leader         # Leader information
/commands/environment    # Environment variables
```

---

## Pod Configuration

### Resource Management

```yaml
spec:
  pod:
    resources:
      requests:
        cpu: 200m
        memory: 256Mi
      limits:
        cpu: 1000m
        memory: 512Mi
```

### Pod Placement

```yaml
spec:
  pod:
    nodeSelector:
      disktype: ssd
    tolerations:
      - key: "dedicated"
        operator: "Equal"
        value: "zookeeper"
        effect: "NoSchedule"
    affinity:
      podAntiAffinity:
        preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 20
            podAffinityTerm:
              topologyKey: kubernetes.io/hostname
```

### Custom Containers

Add sidecars and init containers:

```yaml
spec:
  pod:
    containers:
      - name: sidecar
        image: my-sidecar:latest
    initContainers:
      - name: init
        image: my-init:latest
```

### Environment Variables

```yaml
spec:
  pod:
    env:
      - name: MY_VAR
        value: "my-value"
```

---

## Security

### Service Account

```yaml
spec:
  pod:
    serviceAccountName: zookeeper
```

### Pod Security Context

```yaml
spec:
  pod:
    securityContext:
      runAsUser: 1000
      runAsGroup: 1000
      fsGroup: 1000
```

### Image Pull Secrets

```yaml
spec:
  image:
    pullSecrets:
      - name: my-registry-secret
```

---

## High Availability

### Operator High Availability

- Leader election for operator pods
- Distributed locks prevent split-brain
- Lock name: `zookeeper-operator-lock`

### Cluster High Availability

- Pod anti-affinity spreads pods across nodes (default weight: 20)
- PodDisruptionBudget protects against excessive disruptions
- Graceful shutdown via PreStop hooks
- Termination grace period: 30 seconds (configurable)

### Finalizers

PVC cleanup finalizer ensures safe cluster deletion:

```yaml
# Disable finalizers via operator flag:
--disableFinalizer
```

---

## Cluster Status

The operator maintains comprehensive status information:

```yaml
status:
  replicas: 3
  readyReplicas: 3
  currentVersion: "0.2.15"
  targetVersion: "0.2.15"
  internalClientEndpoint: "10.0.0.1:2181"
  externalClientEndpoint: "N/A"
  metaRootCreated: true
  members:
    ready:
      - zookeeper-0
      - zookeeper-1
      - zookeeper-2
    unready: []
  conditions:
    - type: PodsReady
      status: "True"
    - type: Upgrading
      status: "False"
```

---

## Quick Reference

### Minimal Cluster

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperCluster
metadata:
  name: zookeeper
spec:
  replicas: 3
```

### Full Example

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperCluster
metadata:
  name: zookeeper
spec:
  replicas: 3
  image:
    repository: pravega/zookeeper
    tag: 0.2.15
    pullPolicy: IfNotPresent
  storageType: persistence
  persistence:
    reclaimPolicy: Delete
    spec:
      storageClassName: standard
      resources:
        requests:
          storage: 20Gi
  config:
    initLimit: 10
    tickTime: 2000
    syncLimit: 5
    maxClientCnxns: 100
  pod:
    resources:
      requests:
        cpu: 200m
        memory: 256Mi
      limits:
        cpu: 1000m
        memory: 512Mi
    affinity:
      podAntiAffinity:
        preferredDuringSchedulingIgnoredDuringExecution:
          - weight: 20
            podAffinityTerm:
              topologyKey: kubernetes.io/hostname
  maxUnavailableReplicas: 1
```

---

## Feature Summary Table

| Category | Feature | Status |
|----------|---------|--------|
| **Cluster** | Create/Delete clusters | Supported |
| **Cluster** | Scale (1-7 nodes) | Supported |
| **Cluster** | Rolling restart | Supported |
| **Storage** | Persistent (PVC) | Supported |
| **Storage** | Ephemeral (EmptyDir) | Supported |
| **Upgrades** | Rolling updates | Supported |
| **Upgrades** | Version tracking | Supported |
| **Networking** | Client service | Supported |
| **Networking** | Headless service | Supported |
| **Networking** | Admin server | Supported |
| **Networking** | External LoadBalancer | Supported |
| **Monitoring** | Prometheus metrics | Supported |
| **Monitoring** | Health probes | Supported |
| **Security** | RBAC | Supported |
| **Security** | Service accounts | Supported |
| **Security** | Pod security context | Supported |
| **HA** | Pod anti-affinity | Supported |
| **HA** | PodDisruptionBudget | Supported |
| **HA** | Operator leader election | Supported |
| **Config** | Zookeeper parameters | Fully configurable |
| **Config** | Custom containers | Supported |
| **Config** | Resource limits | Supported |
| **Istio** | Service mesh compatibility | Supported |
| **Backup** | One-time backup to S3 | Supported |
| **Backup** | Scheduled backups | Supported |
| **Backup** | Retention policy | Supported |
| **Restore** | Point-in-time restore | Supported |
| **Restore** | Cross-cluster restore | Supported |
