// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ReportingServiceConfiguration defines the configuration of the diki-reporting-service.
type ReportingServiceConfiguration struct {
	metav1.TypeMeta `json:",inline"`

	// Log contains the logging configuration.
	Log Log `json:"log"`
	// Server contains the configuration of the API and health servers.
	Server ServerConfiguration `json:"server"`
	// Ingest contains the configuration of the report ingestion.
	// +optional
	Ingest IngestConfiguration `json:"ingest"`
	// Auth contains the configuration of the authentication of ingest and retrieve requests.
	Auth AuthConfiguration `json:"auth"`
	// ObjectStore contains the configuration of the object store the reports are stored in.
	ObjectStore ObjectStoreConfiguration `json:"objectStore"`
}

// Log defines the logging configuration.
type Log struct {
	// Level is the level/severity for the logs. Must be one of [info,debug,error]. Defaults to info.
	// +optional
	Level string `json:"level,omitempty"`
	// Format is the output format for the logs. Must be one of [text,json]. Defaults to json.
	// +optional
	Format string `json:"format,omitempty"`
}

// ServerConfiguration contains the configuration of the API and health servers.
type ServerConfiguration struct {
	// API is the server for the ingest and retrieve endpoints. It serves TLS.
	API APIServerConfiguration `json:"api"`
	// Health is the server for the health probes and metrics. It serves plain HTTP and is meant to be reachable
	// only from within the cluster.
	// +optional
	Health HealthServerConfiguration `json:"health"`
}

// APIServerConfiguration contains the configuration of the API server.
type APIServerConfiguration struct {
	// BindAddress is the TCP address the server listens on. Defaults to ":8443".
	// +optional
	BindAddress string `json:"bindAddress,omitempty"`
	// TLS contains the server certificate and key.
	TLS TLSConfiguration `json:"tls"`
}

// HealthServerConfiguration contains the configuration of the health server.
type HealthServerConfiguration struct {
	// BindAddress is the TCP address the server listens on. Defaults to ":8080".
	// +optional
	BindAddress string `json:"bindAddress,omitempty"`
}

// TLSConfiguration contains the paths to a server certificate and key. Both are reloaded when the files change.
type TLSConfiguration struct {
	// CertFile is the path to the PEM-encoded server certificate.
	CertFile string `json:"certFile"`
	// KeyFile is the path to the PEM-encoded private key of the server certificate.
	KeyFile string `json:"keyFile"`
}

// IngestConfiguration contains the configuration of the report ingestion.
type IngestConfiguration struct {
	// MaxReportSize is the maximum size of a report. It applies to the request body as sent and to the report after
	// decompression. Defaults to 64Mi.
	// +optional
	MaxReportSize *resource.Quantity `json:"maxReportSize,omitempty"`
}

// AuthConfiguration contains the configuration of the authentication of ingest and retrieve requests.
type AuthConfiguration struct {
	// WorkloadIdentity contains the configuration of the authentication of ingest requests.
	WorkloadIdentity WorkloadIdentityAuthConfiguration `json:"workloadIdentity"`
	// Garden contains the configuration of the authentication and authorization of retrieve requests.
	Garden GardenAuthConfiguration `json:"garden"`
}

// WorkloadIdentityAuthConfiguration contains the configuration of the authentication of ingest requests with
// Gardener WorkloadIdentity tokens.
type WorkloadIdentityAuthConfiguration struct {
	// Issuer is the URL of the Gardener WorkloadIdentity issuer. It must exactly match the "iss" claim of the tokens.
	Issuer string `json:"issuer"`
	// Audiences are the accepted "aud" values. A token must contain at least one of them.
	Audiences []string `json:"audiences"`
	// AllowedIdentities are the WorkloadIdentities whose tokens are accepted.
	AllowedIdentities []WorkloadIdentityReference `json:"allowedIdentities"`
}

// WorkloadIdentityReference references a WorkloadIdentity in the garden cluster.
type WorkloadIdentityReference struct {
	// Namespace is the namespace of the WorkloadIdentity. Must be "garden".
	Namespace string `json:"namespace"`
	// Name is the name of the WorkloadIdentity.
	Name string `json:"name"`
	// UID is the UID of the WorkloadIdentity.
	UID types.UID `json:"uid"`
}

// GardenAuthConfiguration contains the configuration of the access to the garden cluster, which is used to
// authenticate and authorize retrieve requests.
type GardenAuthConfiguration struct {
	// KubeconfigPath is the path to the kubeconfig of the garden cluster.
	KubeconfigPath string `json:"kubeconfigPath"`
}

// ObjectStoreConfiguration contains the configuration of the object store.
type ObjectStoreConfiguration struct {
	// S3 contains the configuration of an S3-compatible object store.
	S3 S3Configuration `json:"s3"`
}

// S3Configuration contains the configuration of an S3-compatible object store.
type S3Configuration struct {
	// Bucket is the name of the bucket.
	Bucket string `json:"bucket"`
	// Region is the region of the bucket.
	Region string `json:"region"`
	// Endpoint is the https endpoint of an S3-compatible object store, e.g. Ceph RGW or MinIO. Leave empty for AWS S3.
	// +optional
	Endpoint *string `json:"endpoint,omitempty"`
	// STSEndpoint is the https STS endpoint of an S3-compatible object store. Leave empty for AWS.
	// +optional
	STSEndpoint *string `json:"stsEndpoint,omitempty"`
	// CredentialsFile is the path to the AWS shared config file containing the credentials for the object store.
	CredentialsFile string `json:"credentialsFile"`
}
