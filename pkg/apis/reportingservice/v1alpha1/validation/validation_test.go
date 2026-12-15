// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	gomegatypes "github.com/onsi/gomega/types"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"

	reportingservicev1alpha1 "github.com/gardener/gardener-extension-diki/pkg/apis/reportingservice/v1alpha1"
	. "github.com/gardener/gardener-extension-diki/pkg/apis/reportingservice/v1alpha1/validation"
)

var _ = Describe("ValidateReportingServiceConfiguration", func() {
	var cfg *reportingservicev1alpha1.ReportingServiceConfiguration

	BeforeEach(func() {
		cfg = &reportingservicev1alpha1.ReportingServiceConfiguration{
			Server: reportingservicev1alpha1.ServerConfiguration{
				API: reportingservicev1alpha1.APIServerConfiguration{
					TLS: reportingservicev1alpha1.TLSConfiguration{
						CertFile: "/etc/diki/tls.crt",
						KeyFile:  "/etc/diki/tls.key",
					},
				},
			},
			Auth: reportingservicev1alpha1.AuthConfiguration{
				WorkloadIdentity: reportingservicev1alpha1.WorkloadIdentityAuthConfiguration{
					Issuer:    "https://discovery.ingress.garden.example.com/garden/workload-identity/issuer",
					Audiences: []string{"diki-reporting-service"},
					AllowedIdentities: []reportingservicev1alpha1.WorkloadIdentityReference{{
						Namespace: "garden",
						Name:      "diki-reporting-service",
						UID:       "8a5b3c4d-1e2f-4a5b-9c8d-7e6f5a4b3c2d",
					}},
				},
				Garden: reportingservicev1alpha1.GardenAuthConfiguration{
					KubeconfigPath: "/etc/diki/garden-kubeconfig",
				},
			},
			ObjectStore: reportingservicev1alpha1.ObjectStoreConfiguration{
				S3: reportingservicev1alpha1.S3Configuration{ // #nosec G101 -- CredentialsFile is a file path, not a credential.
					Bucket:          "diki-reports",
					Region:          "eu-west-1",
					CredentialsFile: "/etc/diki/s3-credentials",
				},
			},
		}
		reportingservicev1alpha1.SetObjectDefaults_ReportingServiceConfiguration(cfg)
	})

	It("should allow a valid configuration", func() {
		Expect(ValidateReportingServiceConfiguration(cfg)).To(BeEmpty())
	})

	It("should allow custom object store endpoints", func() {
		cfg.ObjectStore.S3.Endpoint = ptr.To("https://minio.local:9000")
		cfg.ObjectStore.S3.STSEndpoint = ptr.To("https://sts.example.com")

		Expect(ValidateReportingServiceConfiguration(cfg)).To(BeEmpty())
	})

	It("should allow omitting the max report size", func() {
		cfg.Ingest.MaxReportSize = nil

		Expect(ValidateReportingServiceConfiguration(cfg)).To(BeEmpty())
	})

	It("should allow allowed identities with the same name but different UIDs", func() {
		recreated := cfg.Auth.WorkloadIdentity.AllowedIdentities[0]
		recreated.UID = "1b2c3d4e-5f6a-4b7c-8d9e-0f1a2b3c4d5e"
		cfg.Auth.WorkloadIdentity.AllowedIdentities = append(cfg.Auth.WorkloadIdentity.AllowedIdentities, recreated)

		Expect(ValidateReportingServiceConfiguration(cfg)).To(BeEmpty())
	})

	DescribeTable("should reject invalid configurations",
		func(mutate func(), errorType field.ErrorType, fieldPath string) {
			mutate()

			Expect(ValidateReportingServiceConfiguration(cfg)).To(ConsistOf(matchError(errorType, fieldPath)))
		},

		Entry("unsupported log level",
			func() { cfg.Log.Level = "trace" }, field.ErrorTypeNotSupported, "log.level"),
		Entry("unsupported log format",
			func() { cfg.Log.Format = "xml" }, field.ErrorTypeNotSupported, "log.format"),

		Entry("API bind address without port",
			func() { cfg.Server.API.BindAddress = "localhost" }, field.ErrorTypeInvalid, "server.api.bindAddress"),
		Entry("API bind address with port out of range",
			func() { cfg.Server.API.BindAddress = ":70000" }, field.ErrorTypeInvalid, "server.api.bindAddress"),
		Entry("health bind address with port 0",
			func() { cfg.Server.Health.BindAddress = ":0" }, field.ErrorTypeInvalid, "server.health.bindAddress"),
		Entry("missing TLS certificate",
			func() { cfg.Server.API.TLS.CertFile = "" }, field.ErrorTypeRequired, "server.api.tls.certFile"),
		Entry("missing TLS key",
			func() { cfg.Server.API.TLS.KeyFile = "" }, field.ErrorTypeRequired, "server.api.tls.keyFile"),

		Entry("zero max report size",
			func() { cfg.Ingest.MaxReportSize = ptr.To(resource.MustParse("0")) }, field.ErrorTypeInvalid, "ingest.maxReportSize"),

		Entry("missing issuer",
			func() { cfg.Auth.WorkloadIdentity.Issuer = "" }, field.ErrorTypeRequired, "auth.workloadIdentity.issuer"),
		Entry("issuer without https",
			func() { cfg.Auth.WorkloadIdentity.Issuer = "http://issuer.example.com" }, field.ErrorTypeInvalid, "auth.workloadIdentity.issuer"),
		Entry("issuer with query",
			func() { cfg.Auth.WorkloadIdentity.Issuer = "https://issuer.example.com?foo=bar" }, field.ErrorTypeInvalid, "auth.workloadIdentity.issuer"),
		Entry("no audiences",
			func() { cfg.Auth.WorkloadIdentity.Audiences = nil }, field.ErrorTypeRequired, "auth.workloadIdentity.audiences"),
		Entry("empty audience",
			func() { cfg.Auth.WorkloadIdentity.Audiences = []string{""} }, field.ErrorTypeRequired, "auth.workloadIdentity.audiences[0]"),
		Entry("duplicate audience",
			func() { cfg.Auth.WorkloadIdentity.Audiences = []string{"a", "a"} }, field.ErrorTypeDuplicate, "auth.workloadIdentity.audiences[1]"),
		Entry("no allowed identities",
			func() { cfg.Auth.WorkloadIdentity.AllowedIdentities = nil }, field.ErrorTypeRequired, "auth.workloadIdentity.allowedIdentities"),
		Entry("allowed identity outside the garden namespace",
			func() { cfg.Auth.WorkloadIdentity.AllowedIdentities[0].Namespace = "garden-foo" }, field.ErrorTypeNotSupported, "auth.workloadIdentity.allowedIdentities[0].namespace"),
		Entry("allowed identity with invalid name",
			func() { cfg.Auth.WorkloadIdentity.AllowedIdentities[0].Name = "Foo_Bar" }, field.ErrorTypeInvalid, "auth.workloadIdentity.allowedIdentities[0].name"),
		Entry("allowed identity without UID",
			func() { cfg.Auth.WorkloadIdentity.AllowedIdentities[0].UID = "" }, field.ErrorTypeRequired, "auth.workloadIdentity.allowedIdentities[0].uid"),
		Entry("allowed identity with a UID that is not a UUID",
			func() { cfg.Auth.WorkloadIdentity.AllowedIdentities[0].UID = "foo" }, field.ErrorTypeInvalid, "auth.workloadIdentity.allowedIdentities[0].uid"),
		Entry("allowed identity with an uppercase UID",
			func() { cfg.Auth.WorkloadIdentity.AllowedIdentities[0].UID = "8A5B3C4D-1E2F-4A5B-9C8D-7E6F5A4B3C2D" }, field.ErrorTypeInvalid, "auth.workloadIdentity.allowedIdentities[0].uid"),
		Entry("duplicate allowed identity UID",
			func() {
				cfg.Auth.WorkloadIdentity.AllowedIdentities = append(cfg.Auth.WorkloadIdentity.AllowedIdentities, cfg.Auth.WorkloadIdentity.AllowedIdentities[0])
			}, field.ErrorTypeDuplicate, "auth.workloadIdentity.allowedIdentities[1].uid"),

		Entry("missing garden kubeconfig",
			func() { cfg.Auth.Garden.KubeconfigPath = "" }, field.ErrorTypeRequired, "auth.garden.kubeconfigPath"),

		Entry("missing bucket",
			func() { cfg.ObjectStore.S3.Bucket = "" }, field.ErrorTypeRequired, "objectStore.s3.bucket"),
		Entry("missing region",
			func() { cfg.ObjectStore.S3.Region = "" }, field.ErrorTypeRequired, "objectStore.s3.region"),
		Entry("missing credentials file",
			func() { cfg.ObjectStore.S3.CredentialsFile = "" }, field.ErrorTypeRequired, "objectStore.s3.credentialsFile"),
		Entry("endpoint without host",
			func() { cfg.ObjectStore.S3.Endpoint = ptr.To("https://") }, field.ErrorTypeInvalid, "objectStore.s3.endpoint"),
		Entry("endpoint without https",
			func() { cfg.ObjectStore.S3.Endpoint = ptr.To("http://s3.example.com") }, field.ErrorTypeInvalid, "objectStore.s3.endpoint"),
		Entry("STS endpoint without https",
			func() { cfg.ObjectStore.S3.STSEndpoint = ptr.To("http://sts.example.com") }, field.ErrorTypeInvalid, "objectStore.s3.stsEndpoint"),
	)
})

func matchError(errorType field.ErrorType, fieldPath string) gomegatypes.GomegaMatcher {
	return PointTo(MatchFields(IgnoreExtras, Fields{
		"Type":  Equal(errorType),
		"Field": Equal(fieldPath),
	}))
}
