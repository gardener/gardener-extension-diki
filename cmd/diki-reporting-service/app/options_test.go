// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	"k8s.io/apimachinery/pkg/api/resource"
)

const minimalConfig = `apiVersion: config.service.diki.gardener.cloud/v1alpha1
kind: ReportingServiceConfiguration
server:
  api:
    tls:
      certFile: /etc/diki/tls.crt
      keyFile: /etc/diki/tls.key
auth:
  workloadIdentity:
    issuer: https://discovery.ingress.garden.example.com/garden/workload-identity/issuer
    audiences:
    - diki-reporting-service
    allowedIdentities:
    - namespace: garden
      name: diki-reporting-service
      uid: 8a5b3c4d-1e2f-4a5b-9c8d-7e6f5a4b3c2d
  garden:
    kubeconfigPath: /etc/diki/garden-kubeconfig
objectStore:
  s3:
    bucket: diki-reports
    region: eu-west-1
    credentialsFile: /etc/diki/s3-credentials
`

var _ = Describe("options", func() {
	var opts *options

	BeforeEach(func() {
		opts = &options{configFile: filepath.Join(GinkgoT().TempDir(), "config.yaml")}
	})

	It("should decode, default and validate the configuration", func() {
		Expect(os.WriteFile(opts.configFile, []byte(minimalConfig), 0600)).To(Succeed())

		Expect(opts.Complete()).To(Succeed())
		Expect(opts.Validate()).To(Succeed())

		Expect(opts.config.Server.API.BindAddress).To(Equal(":8443"))
		Expect(opts.config.Server.Health.BindAddress).To(Equal(":8080"))
		Expect(opts.config.Ingest.MaxReportSize).To(PointTo(Equal(resource.MustParse("64Mi"))))
		logLevel, logFormat := opts.LogConfig()
		Expect(logLevel).To(Equal("info"))
		Expect(logFormat).To(Equal("json"))
	})

	It("should reject unknown fields", func() {
		Expect(os.WriteFile(opts.configFile, []byte(minimalConfig+"unknownField: true\n"), 0600)).To(Succeed())

		Expect(opts.Complete()).To(MatchError(ContainSubstring(`unknown field "unknownField"`)))
	})

	It("should fail without a config file", func() {
		opts.configFile = ""

		Expect(opts.Complete()).To(MatchError("missing config file"))
	})
})
