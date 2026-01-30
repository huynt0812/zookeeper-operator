# Zookeeper Backup and Restore

This document describes how to backup and restore Zookeeper clusters using the Zookeeper Operator's backup/restore feature with S3 storage.

## Overview

The Zookeeper Operator provides two Custom Resource Definitions (CRDs) for backup and restore operations:

- **ZookeeperBackup**: Defines backup configuration and schedules
- **ZookeeperRestore**: Triggers a restore operation from a backup

## Prerequisites

1. A running Zookeeper cluster managed by the operator
2. AWS S3 bucket (or S3-compatible storage like MinIO)
3. AWS credentials with read/write access to the S3 bucket

## Setting Up S3 Credentials

Create a Kubernetes Secret with your AWS credentials:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: s3-credentials
  namespace: default
type: Opaque
stringData:
  AWS_ACCESS_KEY_ID: "your-access-key-id"
  AWS_SECRET_ACCESS_KEY: "your-secret-access-key"
```

```bash
kubectl apply -f s3-credentials.yaml
```

## Creating a Backup

### One-Time Backup

Create a `ZookeeperBackup` resource to trigger an immediate backup:

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperBackup
metadata:
  name: zk-backup
  namespace: default
spec:
  # Name of the ZookeeperCluster to backup
  clusterName: zookeeper

  # S3 storage configuration
  storage:
    type: s3
    s3:
      bucket: my-zookeeper-backups
      region: us-west-2
      prefix: backups  # Optional path prefix
      secretRef:
        name: s3-credentials

  # Number of backups to retain
  retention: 5
```

```bash
kubectl apply -f zk-backup.yaml
```

### Scheduled Backup

For automated backups on a schedule, add a cron expression:

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperBackup
metadata:
  name: zk-backup-scheduled
  namespace: default
spec:
  clusterName: zookeeper

  # Cron schedule: every 6 hours
  schedule: "0 */6 * * *"

  storage:
    type: s3
    s3:
      bucket: my-zookeeper-backups
      region: us-west-2
      secretRef:
        name: s3-credentials

  retention: 10
```

### Using MinIO or S3-Compatible Storage

For MinIO or other S3-compatible storage:

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperBackup
metadata:
  name: zk-backup-minio
  namespace: default
spec:
  clusterName: zookeeper

  storage:
    type: s3
    s3:
      bucket: zookeeper-backups
      endpoint: http://minio.minio-system.svc.cluster.local:9000
      forcePathStyle: true  # Required for MinIO
      secretRef:
        name: minio-credentials

  retention: 5
```

## Checking Backup Status

View the backup status:

```bash
# List all backups
kubectl get zkbackup

# Get detailed status
kubectl describe zkbackup zk-backup

# Check backup phase
kubectl get zkbackup zk-backup -o jsonpath='{.status.phase}'
```

Example output:

```
NAME        CLUSTER     PHASE       LAST BACKUP            BACKUPS   AGE
zk-backup   zookeeper   Completed   2024-01-15T10:30:00Z   3         2d
```

## Restoring from Backup

### Restore to Same Cluster

Create a `ZookeeperRestore` resource to restore from a backup:

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperRestore
metadata:
  name: zk-restore
  namespace: default
spec:
  # Target cluster to restore to
  clusterName: zookeeper

  # Reference to the ZookeeperBackup resource
  backupRef: zk-backup

  # Optional: specific backup ID (defaults to latest)
  # backupId: zk-backup-1705312200

  storage:
    type: s3
    s3:
      bucket: my-zookeeper-backups
      region: us-west-2
      secretRef:
        name: s3-credentials
```

```bash
kubectl apply -f zk-restore.yaml
```

### Restore to Different Cluster

You can restore to a different cluster by specifying a different `clusterName`:

```yaml
apiVersion: zookeeper.pravega.io/v1beta1
kind: ZookeeperRestore
metadata:
  name: zk-restore-to-new
  namespace: default
spec:
  clusterName: zookeeper-new  # Different cluster
  backupRef: zk-backup
  storage:
    type: s3
    s3:
      bucket: my-zookeeper-backups
      region: us-west-2
      secretRef:
        name: s3-credentials
```

## Checking Restore Status

```bash
# List all restores
kubectl get zkrestore

# Get detailed status
kubectl describe zkrestore zk-restore

# Check restore phase
kubectl get zkrestore zk-restore -o jsonpath='{.status.phase}'
```

## Backup Storage Structure

Backups are stored in S3 with the following structure:

```
s3://bucket/[prefix]/cluster-name/backup-id/
├── metadata.json     # Backup metadata
├── zk-backup.tar.gz  # Zookeeper data archive
└── checksum.sha256   # SHA256 checksum
```

### Metadata File

The `metadata.json` file contains:

```json
{
  "backupId": "zk-backup-1705312200",
  "clusterName": "zookeeper",
  "namespace": "default",
  "timestamp": "2024-01-15T10:30:00Z",
  "replicas": 3
}
```

## Advanced Configuration

### Custom Backup Image

Specify a custom image for backup jobs:

```yaml
spec:
  image: my-registry/zk-backup:v1.0.0
```

### Resource Limits

Configure resource limits for backup/restore jobs:

```yaml
spec:
  resources:
    requests:
      memory: "256Mi"
      cpu: "100m"
    limits:
      memory: "512Mi"
      cpu: "500m"
```

## Best Practices

1. **Schedule Regular Backups**: Use scheduled backups for production clusters
2. **Test Restores**: Periodically test restore procedures
3. **Monitor Backup Status**: Set up alerts for backup failures
4. **Retention Policy**: Configure appropriate retention to manage storage costs
5. **Cross-Region Backups**: Consider backing up to a different region for disaster recovery

## Troubleshooting

### Backup Job Fails

Check the backup job logs:

```bash
# Find the backup job
kubectl get jobs -l app=zookeeper-backup

# Get job logs
kubectl logs job/zkbackup-zk-backup-1705312200
```

### Restore Job Fails

Check the restore job logs:

```bash
# Find the restore job
kubectl get jobs -l app=zookeeper-restore

# Get job logs
kubectl logs job/zkrestore-zk-restore-1705312200
```

### Common Issues

| Issue | Solution |
|-------|----------|
| S3 access denied | Verify AWS credentials and bucket permissions |
| Cluster not ready | Ensure ZookeeperCluster is in Ready state |
| Backup not found | Check backup ID exists in ZookeeperBackup status |
| Timeout | Increase job timeout or check network connectivity |

## Limitations

1. **Consistency**: Backups are taken from a single node. For strong consistency, consider scaling down the cluster first.
2. **Large Datasets**: For very large datasets, consider using volume snapshots instead.
3. **Cluster Size Changes**: Restoring to a cluster with a different size may require manual intervention.

## API Reference

### ZookeeperBackup Spec

| Field | Type | Description |
|-------|------|-------------|
| `clusterName` | string | Name of the ZookeeperCluster to backup |
| `storage` | BackupStorage | Storage configuration |
| `schedule` | string | Cron expression for scheduled backups |
| `retention` | int32 | Number of backups to retain (default: 5) |
| `image` | string | Custom backup image |
| `resources` | ResourceRequirements | Compute resources for backup job |

### ZookeeperRestore Spec

| Field | Type | Description |
|-------|------|-------------|
| `clusterName` | string | Name of the ZookeeperCluster to restore to |
| `backupRef` | string | Reference to ZookeeperBackup resource |
| `backupId` | string | Specific backup ID (optional, defaults to latest) |
| `storage` | BackupStorage | Storage configuration |
| `image` | string | Custom restore image |
| `resources` | ResourceRequirements | Compute resources for restore job |

### S3Config

| Field | Type | Description |
|-------|------|-------------|
| `bucket` | string | S3 bucket name |
| `region` | string | AWS region |
| `endpoint` | string | Custom S3 endpoint (for MinIO) |
| `prefix` | string | Path prefix within bucket |
| `secretRef` | SecretReference | Reference to AWS credentials secret |
| `forcePathStyle` | bool | Force path-style addressing (for MinIO) |
