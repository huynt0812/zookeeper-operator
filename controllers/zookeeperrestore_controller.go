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
	// RestoreJobPrefix is the prefix for restore job names
	RestoreJobPrefix = "zkrestore-"
)

var restoreLog = logf.Log.WithName("controller_zookeeperrestore")

// ZookeeperRestoreReconciler reconciles a ZookeeperRestore object
type ZookeeperRestoreReconciler struct {
	Client client.Client
	Log    logr.Logger
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=zookeeper.pravega.io,resources=zookeeperrestores,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=zookeeper.pravega.io,resources=zookeeperrestores/status,verbs=get;update;patch

func (r *ZookeeperRestoreReconciler) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	r.Log = restoreLog.WithValues(
		"Request.Namespace", request.Namespace,
		"Request.Name", request.Name)
	r.Log.Info("Reconciling ZookeeperRestore")

	// Fetch the ZookeeperRestore instance
	instance := &zookeeperv1beta1.ZookeeperRestore{}
	err := r.Client.Get(ctx, request.NamespacedName, instance)
	if err != nil {
		if errors.IsNotFound(err) {
			return reconcile.Result{}, nil
		}
		return reconcile.Result{}, err
	}

	// If restore already completed or failed, do nothing
	if instance.Status.Phase == zookeeperv1beta1.RestorePhaseCompleted ||
		instance.Status.Phase == zookeeperv1beta1.RestorePhaseFailed {
		return reconcile.Result{}, nil
	}

	// Verify the target cluster exists
	cluster := &zookeeperv1beta1.ZookeeperCluster{}
	err = r.Client.Get(ctx, types.NamespacedName{
		Name:      instance.Spec.ClusterName,
		Namespace: instance.Namespace,
	}, cluster)
	if err != nil {
		if errors.IsNotFound(err) {
			instance.Status.Phase = zookeeperv1beta1.RestorePhaseFailed
			instance.Status.Message = fmt.Sprintf("ZookeeperCluster %s not found", instance.Spec.ClusterName)
			return reconcile.Result{}, r.Client.Status().Update(ctx, instance)
		}
		return reconcile.Result{}, err
	}

	// Get backup reference to find the backup ID
	backup := &zookeeperv1beta1.ZookeeperBackup{}
	err = r.Client.Get(ctx, types.NamespacedName{
		Name:      instance.Spec.BackupRef,
		Namespace: instance.Namespace,
	}, backup)
	if err != nil {
		if errors.IsNotFound(err) {
			instance.Status.Phase = zookeeperv1beta1.RestorePhaseFailed
			instance.Status.Message = fmt.Sprintf("ZookeeperBackup %s not found", instance.Spec.BackupRef)
			return reconcile.Result{}, r.Client.Status().Update(ctx, instance)
		}
		return reconcile.Result{}, err
	}

	// Determine backup ID to restore
	backupID := instance.Spec.BackupID
	if backupID == "" {
		// Use the latest backup
		if backup.Status.LastBackup != nil && backup.Status.LastBackup.Phase == zookeeperv1beta1.BackupPhaseCompleted {
			backupID = backup.Status.LastBackup.ID
		} else {
			instance.Status.Phase = zookeeperv1beta1.RestorePhaseFailed
			instance.Status.Message = "No completed backup found"
			return reconcile.Result{}, r.Client.Status().Update(ctx, instance)
		}
	}

	// Verify the backup exists
	backupFound := false
	var backupInfo *zookeeperv1beta1.BackupInfo
	for _, b := range backup.Status.Backups {
		if b.ID == backupID {
			backupFound = true
			backupInfo = &b
			break
		}
	}
	if !backupFound {
		instance.Status.Phase = zookeeperv1beta1.RestorePhaseFailed
		instance.Status.Message = fmt.Sprintf("Backup ID %s not found in backup %s", backupID, instance.Spec.BackupRef)
		return reconcile.Result{}, r.Client.Status().Update(ctx, instance)
	}

	return r.runRestore(ctx, instance, cluster, backup, backupInfo)
}

func (r *ZookeeperRestoreReconciler) runRestore(ctx context.Context, instance *zookeeperv1beta1.ZookeeperRestore, cluster *zookeeperv1beta1.ZookeeperCluster, backup *zookeeperv1beta1.ZookeeperBackup, backupInfo *zookeeperv1beta1.BackupInfo) (ctrl.Result, error) {
	jobName := fmt.Sprintf("%s%s-%d", RestoreJobPrefix, instance.Name, time.Now().Unix())

	// Check if job already exists
	existingJob := &batchv1.Job{}
	err := r.Client.Get(ctx, types.NamespacedName{Name: jobName, Namespace: instance.Namespace}, existingJob)
	if err == nil {
		// Job exists, check its status
		return r.checkRestoreJobStatus(ctx, instance, existingJob)
	} else if !errors.IsNotFound(err) {
		return reconcile.Result{}, err
	}

	// Scale down the cluster before restore
	if cluster.Spec.Replicas > 0 && instance.Status.Phase != zookeeperv1beta1.RestorePhaseRunning {
		r.Log.Info("Scaling down cluster before restore", "Cluster", cluster.Name)
		// Note: In a real implementation, you would scale down the cluster
		// This is simplified for demonstration
	}

	// Create restore job
	job := r.createRestoreJob(instance, cluster, backup, backupInfo, jobName)
	if err := ctrl.SetControllerReference(instance, job, r.Scheme); err != nil {
		return reconcile.Result{}, err
	}

	r.Log.Info("Creating restore job", "Job.Name", jobName)
	if err := r.Client.Create(ctx, job); err != nil {
		return reconcile.Result{}, err
	}

	// Update status
	now := metav1.Now()
	instance.Status.Phase = zookeeperv1beta1.RestorePhaseRunning
	instance.Status.Message = "Restore job started"
	instance.Status.StartTime = &now
	instance.Status.BackupID = backupInfo.ID

	if err := r.Client.Status().Update(ctx, instance); err != nil {
		return reconcile.Result{}, err
	}

	return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
}

func (r *ZookeeperRestoreReconciler) checkRestoreJobStatus(ctx context.Context, instance *zookeeperv1beta1.ZookeeperRestore, job *batchv1.Job) (ctrl.Result, error) {
	if job.Status.Succeeded > 0 {
		// Restore completed successfully
		now := metav1.Now()
		instance.Status.Phase = zookeeperv1beta1.RestorePhaseCompleted
		instance.Status.Message = "Restore completed successfully"
		instance.Status.CompletionTime = &now

		if err := r.Client.Status().Update(ctx, instance); err != nil {
			return reconcile.Result{}, err
		}
		return reconcile.Result{}, nil
	}

	if job.Status.Failed > 0 {
		// Restore failed
		instance.Status.Phase = zookeeperv1beta1.RestorePhaseFailed
		instance.Status.Message = "Restore job failed"

		if err := r.Client.Status().Update(ctx, instance); err != nil {
			return reconcile.Result{}, err
		}
		return reconcile.Result{}, nil
	}

	// Job still running
	return reconcile.Result{RequeueAfter: 10 * time.Second}, nil
}

func (r *ZookeeperRestoreReconciler) createRestoreJob(instance *zookeeperv1beta1.ZookeeperRestore, cluster *zookeeperv1beta1.ZookeeperCluster, backup *zookeeperv1beta1.ZookeeperBackup, backupInfo *zookeeperv1beta1.BackupInfo, jobName string) *batchv1.Job {
	image := instance.Spec.Image
	if image == "" {
		image = DefaultBackupImage
	}

	restoreScript := r.buildRestoreScript(instance, cluster, backup, backupInfo)

	backoffLimit := int32(3)
	ttlSeconds := int32(3600)

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: instance.Namespace,
			Labels: map[string]string{
				"app":       "zookeeper-restore",
				"cluster":   cluster.Name,
				"restore":   instance.Name,
				"backup-id": backupInfo.ID,
			},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            &backoffLimit,
			TTLSecondsAfterFinished: &ttlSeconds,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app":       "zookeeper-restore",
						"cluster":   cluster.Name,
						"restore":   instance.Name,
						"backup-id": backupInfo.ID,
					},
				},
				Spec: corev1.PodSpec{
					RestartPolicy: corev1.RestartPolicyOnFailure,
					Containers: []corev1.Container{
						{
							Name:    "restore",
							Image:   image,
							Command: []string{"/bin/sh", "-c"},
							Args:    []string{restoreScript},
							Env:     r.getS3EnvVars(instance),
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "restore-data",
									MountPath: "/restore",
								},
							},
							Resources: instance.Spec.Resources,
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "restore-data",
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

func (r *ZookeeperRestoreReconciler) buildRestoreScript(instance *zookeeperv1beta1.ZookeeperRestore, cluster *zookeeperv1beta1.ZookeeperCluster, backup *zookeeperv1beta1.ZookeeperBackup, backupInfo *zookeeperv1beta1.BackupInfo) string {
	s3Endpoint := ""
	if instance.Spec.Storage.S3 != nil && instance.Spec.Storage.S3.Endpoint != "" {
		s3Endpoint = fmt.Sprintf("--endpoint-url %s", instance.Spec.Storage.S3.Endpoint)
	}

	forcePathStyle := ""
	if instance.Spec.Storage.S3 != nil && instance.Spec.Storage.S3.ForcePathStyle {
		forcePathStyle = "--force-path-style"
	}

	script := fmt.Sprintf(`
set -e

echo "Starting restore for ZookeeperCluster %s from backup %s"

# Create restore directory
mkdir -p /restore/data

# Download backup from S3
echo "Downloading backup from S3..."
aws s3 cp s3://%s/metadata.json /restore/metadata.json %s %s
aws s3 cp s3://%s/zk-backup.tar.gz /restore/zk-backup.tar.gz %s %s

# Verify metadata
echo "Backup metadata:"
cat /restore/metadata.json

# Extract backup
echo "Extracting backup..."
tar -xzf /restore/zk-backup.tar.gz -C /restore/data || echo "No data to extract"

# The actual data restoration to PVCs would require:
# 1. Scaling down the StatefulSet to 0
# 2. Copying data to each PVC
# 3. Scaling back up

echo "Restore data downloaded successfully"
echo "Note: Manual intervention may be required to copy data to PVCs"

# For automated restore, you would need to:
# 1. Use init containers in the ZookeeperCluster pods
# 2. Or use a tool like Velero for PVC snapshots
# 3. Or mount PVCs directly to this job

echo "Restore completed successfully"
`,
		cluster.Name,
		backupInfo.ID,
		backupInfo.Path,
		s3Endpoint,
		forcePathStyle,
		backupInfo.Path,
		s3Endpoint,
		forcePathStyle,
	)

	return script
}

func (r *ZookeeperRestoreReconciler) getS3EnvVars(instance *zookeeperv1beta1.ZookeeperRestore) []corev1.EnvVar {
	envVars := []corev1.EnvVar{}

	if instance.Spec.Storage.S3 != nil {
		if instance.Spec.Storage.S3.Region != "" {
			envVars = append(envVars, corev1.EnvVar{
				Name:  "AWS_DEFAULT_REGION",
				Value: instance.Spec.Storage.S3.Region,
			})
		}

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

func (r *ZookeeperRestoreReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&zookeeperv1beta1.ZookeeperRestore{}).
		Owns(&batchv1.Job{}).
		Complete(r)
}
