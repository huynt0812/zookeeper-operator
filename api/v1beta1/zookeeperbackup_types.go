/**
 * Copyright (c) 2018 Dell Inc., or its subsidiaries. All Rights Reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 */

package v1beta1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BackupPhase represents the current phase of the backup
type BackupPhase string

const (
	// BackupPhasePending indicates the backup has not started
	BackupPhasePending BackupPhase = "Pending"
	// BackupPhaseRunning indicates the backup is in progress
	BackupPhaseRunning BackupPhase = "Running"
	// BackupPhaseCompleted indicates the backup completed successfully
	BackupPhaseCompleted BackupPhase = "Completed"
	// BackupPhaseFailed indicates the backup failed
	BackupPhaseFailed BackupPhase = "Failed"
)

// RestorePhase represents the current phase of the restore
type RestorePhase string

const (
	// RestorePhasePending indicates the restore has not started
	RestorePhasePending RestorePhase = "Pending"
	// RestorePhaseRunning indicates the restore is in progress
	RestorePhaseRunning RestorePhase = "Running"
	// RestorePhaseCompleted indicates the restore completed successfully
	RestorePhaseCompleted RestorePhase = "Completed"
	// RestorePhaseFailed indicates the restore failed
	RestorePhaseFailed RestorePhase = "Failed"
)

// S3Config defines the S3 storage configuration
type S3Config struct {
	// Bucket is the S3 bucket name
	// +kubebuilder:validation:Required
	Bucket string `json:"bucket"`

	// Region is the AWS region
	// +optional
	Region string `json:"region,omitempty"`

	// Endpoint is the S3 endpoint URL (for S3-compatible storage like MinIO)
	// +optional
	Endpoint string `json:"endpoint,omitempty"`

	// Prefix is the path prefix within the bucket
	// +optional
	Prefix string `json:"prefix,omitempty"`

	// SecretRef is a reference to a Secret containing AWS credentials
	// The secret should contain 'AWS_ACCESS_KEY_ID' and 'AWS_SECRET_ACCESS_KEY' keys
	// +kubebuilder:validation:Required
	SecretRef corev1.SecretReference `json:"secretRef"`

	// ForcePathStyle forces path-style addressing (required for MinIO)
	// +optional
	ForcePathStyle bool `json:"forcePathStyle,omitempty"`
}

// BackupStorage defines the storage location for backups
type BackupStorage struct {
	// Type is the storage type (currently only "s3" is supported)
	// +kubebuilder:validation:Enum=s3
	// +kubebuilder:default=s3
	Type string `json:"type"`

	// S3 is the S3 storage configuration
	// +optional
	S3 *S3Config `json:"s3,omitempty"`
}

// ZookeeperBackupSpec defines the desired state of ZookeeperBackup
type ZookeeperBackupSpec struct {
	// ClusterName is the name of the ZookeeperCluster to backup
	// +kubebuilder:validation:Required
	ClusterName string `json:"clusterName"`

	// Storage defines where to store the backup
	// +kubebuilder:validation:Required
	Storage BackupStorage `json:"storage"`

	// Schedule is a cron expression for scheduled backups
	// If empty, backup will be triggered once immediately
	// +optional
	Schedule string `json:"schedule,omitempty"`

	// Retention defines how many backups to keep
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=5
	// +optional
	Retention int32 `json:"retention,omitempty"`

	// Image is the backup sidecar image
	// +optional
	Image string `json:"image,omitempty"`

	// Resources defines the compute resources for the backup job
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
}

// BackupInfo contains information about a single backup
type BackupInfo struct {
	// ID is the unique identifier of the backup
	ID string `json:"id"`

	// Path is the full path to the backup in storage
	Path string `json:"path"`

	// StartTime is when the backup started
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// CompletionTime is when the backup completed
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`

	// SizeBytes is the size of the backup in bytes
	SizeBytes int64 `json:"sizeBytes,omitempty"`

	// Phase is the current phase of this backup
	Phase BackupPhase `json:"phase"`

	// Message provides additional information about the backup status
	Message string `json:"message,omitempty"`
}

// ZookeeperBackupStatus defines the observed state of ZookeeperBackup
type ZookeeperBackupStatus struct {
	// Phase is the current phase of the backup operation
	Phase BackupPhase `json:"phase,omitempty"`

	// LastBackup contains information about the last backup
	LastBackup *BackupInfo `json:"lastBackup,omitempty"`

	// Backups is a list of all available backups
	Backups []BackupInfo `json:"backups,omitempty"`

	// NextScheduledTime is the next scheduled backup time (for scheduled backups)
	NextScheduledTime *metav1.Time `json:"nextScheduledTime,omitempty"`

	// Message provides additional information about the current status
	Message string `json:"message,omitempty"`

	// Conditions represent the latest available observations
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=zkbackup
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.clusterName`,description="The ZookeeperCluster being backed up"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`,description="Current backup phase"
// +kubebuilder:printcolumn:name="Last Backup",type=date,JSONPath=`.status.lastBackup.completionTime`,description="Last successful backup time"
// +kubebuilder:printcolumn:name="Backups",type=integer,JSONPath=`.status.backups`,description="Number of available backups"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// ZookeeperBackup is the Schema for the zookeeperbackups API
type ZookeeperBackup struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ZookeeperBackupSpec   `json:"spec,omitempty"`
	Status ZookeeperBackupStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ZookeeperBackupList contains a list of ZookeeperBackup
type ZookeeperBackupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ZookeeperBackup `json:"items"`
}

// ZookeeperRestoreSpec defines the desired state of ZookeeperRestore
type ZookeeperRestoreSpec struct {
	// ClusterName is the name of the ZookeeperCluster to restore to
	// +kubebuilder:validation:Required
	ClusterName string `json:"clusterName"`

	// BackupRef is a reference to the ZookeeperBackup resource
	// +kubebuilder:validation:Required
	BackupRef string `json:"backupRef"`

	// BackupID is the specific backup ID to restore from
	// If empty, the latest backup will be used
	// +optional
	BackupID string `json:"backupId,omitempty"`

	// Storage defines where the backup is stored (must match the backup's storage)
	// +kubebuilder:validation:Required
	Storage BackupStorage `json:"storage"`

	// Image is the restore sidecar image
	// +optional
	Image string `json:"image,omitempty"`

	// Resources defines the compute resources for the restore job
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`
}

// ZookeeperRestoreStatus defines the observed state of ZookeeperRestore
type ZookeeperRestoreStatus struct {
	// Phase is the current phase of the restore operation
	Phase RestorePhase `json:"phase,omitempty"`

	// StartTime is when the restore started
	StartTime *metav1.Time `json:"startTime,omitempty"`

	// CompletionTime is when the restore completed
	CompletionTime *metav1.Time `json:"completionTime,omitempty"`

	// BackupID is the backup ID being restored
	BackupID string `json:"backupId,omitempty"`

	// Message provides additional information about the current status
	Message string `json:"message,omitempty"`

	// Conditions represent the latest available observations
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=zkrestore
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.clusterName`,description="The ZookeeperCluster being restored"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`,description="Current restore phase"
// +kubebuilder:printcolumn:name="Backup ID",type=string,JSONPath=`.status.backupId`,description="Backup being restored"
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// ZookeeperRestore is the Schema for the zookeeperrestores API
type ZookeeperRestore struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ZookeeperRestoreSpec   `json:"spec,omitempty"`
	Status ZookeeperRestoreStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ZookeeperRestoreList contains a list of ZookeeperRestore
type ZookeeperRestoreList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ZookeeperRestore `json:"items"`
}

func init() {
	SchemeBuilder.Register(&ZookeeperBackup{}, &ZookeeperBackupList{})
	SchemeBuilder.Register(&ZookeeperRestore{}, &ZookeeperRestoreList{})
}
