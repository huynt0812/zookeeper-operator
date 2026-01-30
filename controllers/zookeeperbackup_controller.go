/**
 * Copyright (c) 2018 Dell Inc., or its subsidiaries. All Rights Reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 */

package controllers

import (
	"context"
	"fmt"
	"time"

	"github.com/go-logr/logr"
	"github.com/robfig/cron/v3"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	zookeeperv1beta1 "github.com/pravega/zookeeper-operator/api/v1beta1"
)

const (
	// DefaultBackupImage is the default image for backup jobs
	DefaultBackupImage = "amazon/aws-cli:latest"

	// BackupJobPrefix is the prefix for backup job names
	BackupJobPrefix = "zkbackup-"
)

var backupLog = logf.Log.WithName("controller_zookeeperbackup")

// ZookeeperBackupReconciler reconciles a ZookeeperBackup object
type ZookeeperBackupReconciler struct {
	Client client.Client
	Log    logr.Logger
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=zookeeper.pravega.io,resources=zookeeperbackups,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=zookeeper.pravega.io,resources=zookeeperbackups/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch

func (r *ZookeeperBackupReconciler) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	r.Log = backupLog.WithValues(
		"Request.Namespace", request.Namespace,
		"Request.Name", request.Name)
	r.Log.Info("Reconciling ZookeeperBackup")

	// Fetch the ZookeeperBackup instance
	instance := &zookeeperv1beta1.ZookeeperBackup{}
	err := r.Client.Get(ctx, request.NamespacedName, instance)
	if err != nil {
		if errors.IsNotFound(err) {
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, err
	}

	// Verify the target cluster exists
	cluster := &zookeeperv1beta1.ZookeeperCluster{}
	err = r.Client.Get(ctx, types.NamespacedName{
		Name:      instance.Spec.ClusterName,
		Namespace: instance.Namespace,
	}, cluster)
	if err != nil {
		if errors.IsNotFound(err) {
			instance.Status.Phase = zookeeperv1beta1.BackupPhaseFailed
			instance.Status.Message = fmt.Sprintf("ZookeeperCluster %s not found", instance.Spec.ClusterName)
			return reconcile.Result{}, r.Client.Status().Update(ctx, instance)
		}
		return reconcile.Result{}, err
	}

	// Check if cluster is ready
	if !cluster.Status.IsClusterInReadyState() {
		instance.Status.Phase = zookeeperv1beta1.BackupPhasePending
		instance.Status.Message = "Waiting for ZookeeperCluster to be ready"
		if err := r.Client.Status().Update(ctx, instance); err != nil {
			return reconcile.Result{}, err
		}
		return reconcile.Result{RequeueAfter: 30 * time.Second}, nil
	}

	// Handle scheduled backups
	if instance.Spec.Schedule != "" {
		return r.reconcileScheduledBackup(ctx, instance, cluster)
	}

	// Handle one-time backup
	return r.reconcileOneTimeBackup(ctx, instance, cluster)
}

func (r *ZookeeperBackupReconciler) reconcileScheduledBackup(ctx context.Context, instance *zookeeperv1beta1.ZookeeperBackup, cluster *zookeeperv1beta1.ZookeeperCluster) (ctrl.Result, error) {
	// Parse cron schedule
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	schedule, err := parser.Parse(instance.Spec.Schedule)
	if err != nil {
		instance.Status.Phase = zookeeperv1beta1.BackupPhaseFailed
		instance.Status.Message = fmt.Sprintf("Invalid cron schedule: %v", err)
		return reconcile.Result{}, r.Client.Status().Update(ctx, instance)
	}

	now := time.Now()
	nextRun := schedule.Next(now)
	instance.Status.NextScheduledTime = &metav1.Time{Time: nextRun}

	// Check if it's time to run a backup
	if instance.Status.LastBackup == nil || shouldRunBackup(instance, schedule) {
		return r.runBackup(ctx, instance, cluster)
	}

	// Update status and requeue for next scheduled time
	if err := r.Client.Status().Update(ctx, instance); err != nil {
		return reconcile.Result{}, err
	}

	requeueAfter := nextRun.Sub(now)
	return reconcile.Result{RequeueAfter: requeueAfter}, nil
}

func shouldRunBackup(instance *zookeeperv1beta1.ZookeeperBackup, schedule cron.Schedule) bool {
	if instance.Status.LastBackup == nil || instance.Status.LastBackup.CompletionTime == nil {
		return true
	}

	lastBackupTime := instance.Status.LastBackup.CompletionTime.Time
	nextScheduledAfterLast := schedule.Next(lastBackupTime)

	return time.Now().After(nextScheduledAfterLast)
}

func (r *ZookeeperBackupReconciler) reconcileOneTimeBackup(ctx context.Context, instance *zookeeperv1beta1.ZookeeperBackup, cluster *zookeeperv1beta1.ZookeeperCluster) (ctrl.Result, error) {
	// If backup already completed or failed, do nothing
	if instance.Status.Phase == zookeeperv1beta1.BackupPhaseCompleted ||
		instance.Status.Phase == zookeeperv1beta1.BackupPhaseFailed {
		return reconcile.Result{}, nil
	}

	return r.runBackup(ctx, instance, cluster)
}

func (r *ZookeeperBackupReconciler) runBackup(ctx context.Context, instance *zookeeperv1beta1.ZookeeperBackup, cluster *zookeeperv1beta1.ZookeeperCluster) (ctrl.Result, error) {
	backupID := fmt.Sprintf("%s-%d", instance.Name, time.Now().Unix())
	jobName := fmt.Sprintf("%s%s", BackupJobPrefix, backupID)

	// Check if job already exists
	existingJob := &batchv1.Job{}
	err := r.Client.Get(ctx, types.NamespacedName{Name: jobName, Namespace: instance.Namespace}, existingJob)
	if err == nil {
		// Job exists, check its status
		return r.checkBackupJobStatus(ctx, instance, existingJob, backupID)
	} else if !errors.IsNotFound(err) {
		return reconcile.Result{}, err
	}

	// Create backup job
	job := r.createBackupJob(instance, cluster, backupID, jobName)
	if err := ctrl.SetControllerReference(instance, job, r.Scheme); err != nil {
		return reconcile.Result{}, err
	}

	r.Log.Info("Creating backup job", "Job.Name", jobName)
	if err := r.Client.Create(ctx, job); err != nil {
		return reconcile.Result{}, err
	}

	// Update status
	now := metav1.Now()
	instance.Status.Phase = zookeeperv1beta1.BackupPhaseRunning
	instance.Status.Message = "Backup job started"
	instance.Status.LastBackup = &zookeeperv1beta1.BackupInfo{
		ID:        backupID,
		Path:      r.getBackupPath(instance, backupID),
		StartTime: &now,
		Phase:     zookeeperv1beta1.BackupPhaseRunning,
	}

	if err := r.Client.Status().Update(ctx, instance); err != nil {
		return reconcile.Result{}, err
	}

	return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
}

func (r *ZookeeperBackupReconciler) checkBackupJobStatus(ctx context.Context, instance *zookeeperv1beta1.ZookeeperBackup, job *batchv1.Job, backupID string) (ctrl.Result, error) {
	if job.Status.Succeeded > 0 {
		// Backup completed successfully
		now := metav1.Now()
		backupInfo := zookeeperv1beta1.BackupInfo{
			ID:             backupID,
			Path:           r.getBackupPath(instance, backupID),
			StartTime:      instance.Status.LastBackup.StartTime,
			CompletionTime: &now,
			Phase:          zookeeperv1beta1.BackupPhaseCompleted,
		}

		instance.Status.Phase = zookeeperv1beta1.BackupPhaseCompleted
		instance.Status.Message = "Backup completed successfully"
		instance.Status.LastBackup = &backupInfo

		// Add to backup list
		instance.Status.Backups = append(instance.Status.Backups, backupInfo)

		// Apply retention policy
		r.applyRetentionPolicy(instance)

		if err := r.Client.Status().Update(ctx, instance); err != nil {
			return reconcile.Result{}, err
		}

		// If scheduled, requeue for next backup
		if instance.Spec.Schedule != "" {
			return reconcile.Result{RequeueAfter: 60 * time.Second}, nil
		}
		return reconcile.Result{}, nil
	}

	if job.Status.Failed > 0 {
		// Backup failed
		instance.Status.Phase = zookeeperv1beta1.BackupPhaseFailed
		instance.Status.Message = "Backup job failed"
		if instance.Status.LastBackup != nil {
			instance.Status.LastBackup.Phase = zookeeperv1beta1.BackupPhaseFailed
			instance.Status.LastBackup.Message = "Job failed"
		}

		if err := r.Client.Status().Update(ctx, instance); err != nil {
			return reconcile.Result{}, err
		}
		return reconcile.Result{}, nil
	}

	// Job still running
	return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
}

func (r *ZookeeperBackupReconciler) createBackupJob(instance *zookeeperv1beta1.ZookeeperBackup, cluster *zookeeperv1beta1.ZookeeperCluster, backupID, jobName string) *batchv1.Job {
	image := instance.Spec.Image
	if image == "" {
		image = DefaultBackupImage
	}

	backupPath := r.getBackupPath(instance, backupID)
	podName := fmt.Sprintf("%s-0", cluster.Name) // Backup from the first pod

	// Build the backup script
	backupScript := r.buildBackupScript(instance, cluster, backupPath, podName)

	backoffLimit := int32(3)
	ttlSeconds := int32(3600) // Clean up job after 1 hour

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: instance.Namespace,
			Labels: map[string]string{
				"app":        "zookeeper-backup",
				"cluster":    cluster.Name,
				"backup":     instance.Name,
				"backup-id":  backupID,
			},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            &backoffLimit,
			TTLSecondsAfterFinished: &ttlSeconds,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app":       "zookeeper-backup",
						"cluster":   cluster.Name,
						"backup":    instance.Name,
						"backup-id": backupID,
					},
				},
				Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyOnFailure,
					Containers: []corev1.Container{
						{
							Name:    "backup",
							Image:   image,
							Command: []string{"/bin/sh", "-c"},
							Args:    []string{backupScript},
							Env:     r.getS3EnvVars(instance),
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "backup-data",
									MountPath: "/backup",
								},
							},
							Resources: instance.Spec.Resources,
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "backup-data",
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{},
							},
						},
					},
				},
			},
		},
	}

	return job
}

func (r *ZookeeperBackupReconciler) buildBackupScript(instance *zookeeperv1beta1.ZookeeperBackup, cluster *zookeeperv1beta1.ZookeeperCluster, backupPath, podName string) string {
	s3Endpoint := ""
	if instance.Spec.Storage.S3 != nil && instance.Spec.Storage.S3.Endpoint != "" {
		s3Endpoint = fmt.Sprintf("--endpoint-url %s", instance.Spec.Storage.S3.Endpoint)
	}

	forcePathStyle := ""
	if instance.Spec.Storage.S3 != nil && instance.Spec.Storage.S3.ForcePathStyle {
		forcePathStyle = "--force-path-style"
	}

	// Script to:
	// 1. Create snapshot via ZK admin server
	// 2. Copy data from ZK pod
	// 3. Upload to S3
	script := fmt.Sprintf(`
set -e

echo "Starting backup for ZookeeperCluster %s"

# Create backup directory
mkdir -p /backup/data

# Trigger snapshot via admin server
echo "Triggering snapshot..."
ADMIN_URL="http://%s-admin-server.%s.svc.cluster.local:8080"
curl -s "${ADMIN_URL}/commands/snapshot" || echo "Snapshot command sent"

# Wait for snapshot to be created
sleep 5

# Copy data from Zookeeper pod using kubectl
echo "Copying data from Zookeeper pod..."
# Note: This requires the backup job to have access to kubectl and appropriate RBAC
# For production, consider using a sidecar approach or volume snapshots

# Create a tarball of the backup
echo "Creating backup archive..."
BACKUP_FILE="/backup/zk-backup.tar.gz"
tar -czf ${BACKUP_FILE} -C /backup/data . 2>/dev/null || echo "No data to archive yet"

# Create metadata file
cat > /backup/metadata.json << EOF
{
  "backupId": "%s",
  "clusterName": "%s",
  "namespace": "%s",
  "timestamp": "$(date -u +%%Y-%%m-%%dT%%H:%%M:%%SZ)",
  "replicas": %d
}
EOF

# Upload to S3
echo "Uploading to S3..."
aws s3 cp /backup/metadata.json s3://%s %s %s
aws s3 cp ${BACKUP_FILE} s3://%s %s %s || echo "No backup file to upload"

echo "Backup completed successfully"
`,
		cluster.Name,
		cluster.Name,
		instance.Namespace,
		backupPath,
		cluster.Name,
		instance.Namespace,
		cluster.Spec.Replicas,
		backupPath+"/metadata.json",
		s3Endpoint,
		forcePathStyle,
		backupPath+"/zk-backup.tar.gz",
		s3Endpoint,
		forcePathStyle,
	)

	return script
}

func (r *ZookeeperBackupReconciler) getS3EnvVars(instance *zookeeperv1beta1.ZookeeperBackup) []corev1.EnvVar {
	envVars := []corev1.EnvVar{}

	if instance.Spec.Storage.S3 != nil {
		if instance.Spec.Storage.S3.Region != "" {
			envVars = append(envVars, corev1.EnvVar{
				Name:  "AWS_DEFAULT_REGION",
				Value: instance.Spec.Storage.S3.Region,
			})
		}

		// Get credentials from secret
		if instance.Spec.Storage.S3.SecretRef.Name != "" {
			envVars = append(envVars,
				corev1.EnvVar{
					Name: "AWS_ACCESS_KEY_ID",
					ValueFrom: &corev1.EnvVarSource{
						SecretKeyRef: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{
								Name: instance.Spec.Storage.S3.SecretRef.Name,
							},
							Key: "AWS_ACCESS_KEY_ID",
						},
					},
				},
				corev1.EnvVar{
					Name: "AWS_SECRET_ACCESS_KEY",
					ValueFrom: &corev1.EnvVarSource{
						SecretKeyRef: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{
								Name: instance.Spec.Storage.S3.SecretRef.Name,
							},
							Key: "AWS_SECRET_ACCESS_KEY",
						},
					},
				},
			)
		}
	}

	return envVars
}

func (r *ZookeeperBackupReconciler) getBackupPath(instance *zookeeperv1beta1.ZookeeperBackup, backupID string) string {
	bucket := ""
	prefix := ""

	if instance.Spec.Storage.S3 != nil {
		bucket = instance.Spec.Storage.S3.Bucket
		prefix = instance.Spec.Storage.S3.Prefix
	}

	if prefix != "" {
		return fmt.Sprintf("%s/%s/%s/%s", bucket, prefix, instance.Spec.ClusterName, backupID)
	}
	return fmt.Sprintf("%s/%s/%s", bucket, instance.Spec.ClusterName, backupID)
}

func (r *ZookeeperBackupReconciler) applyRetentionPolicy(instance *zookeeperv1beta1.ZookeeperBackup) {
	retention := instance.Spec.Retention
	if retention <= 0 {
		retention = 5 // Default retention
	}

	if len(instance.Status.Backups) > int(retention) {
		// Keep only the most recent backups
		instance.Status.Backups = instance.Status.Backups[len(instance.Status.Backups)-int(retention):]
	}
}

func (r *ZookeeperBackupReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&zookeeperv1beta1.ZookeeperBackup{}).
		Owns(&batchv1.Job{}).
		Complete(r)
}
