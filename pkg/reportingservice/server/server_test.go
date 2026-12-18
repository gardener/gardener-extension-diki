// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/gardener/gardener-extension-diki/pkg/reportingservice/server"
)

var _ = Describe("Server", func() {
	var (
		ctx    context.Context
		cancel context.CancelFunc

		opts         server.Options
		apiClient    *http.Client
		healthClient *http.Client
		healthBase   string
		apiBase      string
	)

	BeforeEach(func() {
		ctx, cancel = context.WithCancel(context.Background())
		DeferCleanup(cancel)

		certFile, keyFile, rootCAs := writeSelfSignedCertificate(GinkgoT().TempDir())
		// Without keep-alives, the clients leave no unused connections behind, for which a graceful shutdown would wait.
		apiClient = &http.Client{Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{RootCAs: rootCAs, MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		}}
		healthClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

		opts = server.Options{
			APIBindAddress: freeAddress(),
			TLS: server.TLSOptions{
				CertFile: certFile,
				KeyFile:  keyFile,
			},
			HealthBindAddress: freeAddress(),
		}
		apiBase = "https://" + opts.APIBindAddress
		healthBase = "http://" + opts.HealthBindAddress
	})

	start := func(srv *server.Server) <-chan error {
		errCh := make(chan error, 1)
		go func() { errCh <- srv.Start(ctx) }()
		return errCh
	}

	It("should serve the API over TLS and shut down gracefully", func() {
		srv := server.New(logr.Discard(), nil, opts)
		srv.Handle("GET /v1/test/{id}", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("ok"))
		}))

		errCh := start(srv)

		Eventually(func() (int, error) { return statusCode(healthClient, healthBase+"/readyz") }).Should(Equal(http.StatusOK))
		Expect(statusCode(healthClient, healthBase+"/healthz")).To(Equal(http.StatusOK))

		Expect(statusCode(apiClient, apiBase+"/v1/test/abc")).To(Equal(http.StatusOK))

		cancel()
		Eventually(errCh).Should(Receive(BeNil()))
	})

	It("should report not ready while a readyz check fails", func() {
		srv := server.New(logr.Discard(), nil, opts)
		Expect(srv.AddReadyzCheck("failing", func(_ *http.Request) error { return errors.New("not ready") })).To(Succeed())

		start(srv)

		Eventually(func() (int, error) { return statusCode(healthClient, healthBase+"/healthz") }).Should(Equal(http.StatusOK))
		Expect(statusCode(healthClient, healthBase+"/readyz")).To(Equal(http.StatusInternalServerError))
	})

	It("should fail to start if the TLS certificate cannot be loaded", func() {
		opts.TLS.CertFile = filepath.Join(GinkgoT().TempDir(), "missing.crt")
		srv := server.New(logr.Discard(), nil, opts)

		Expect(srv.Start(ctx)).To(MatchError(ContainSubstring("failed to load TLS certificate")))
	})
})

func statusCode(client *http.Client, url string) (int, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}

	return resp.StatusCode, resp.Body.Close()
}

func freeAddress() string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())
	address := listener.Addr().String()
	Expect(listener.Close()).To(Succeed())

	return address
}

func writeSelfSignedCertificate(dir string) (string, string, *x509.CertPool) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	Expect(err).NotTo(HaveOccurred())

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	Expect(err).NotTo(HaveOccurred())
	cert, err := x509.ParseCertificate(certDER)
	Expect(err).NotTo(HaveOccurred())
	keyDER, err := x509.MarshalECPrivateKey(key)
	Expect(err).NotTo(HaveOccurred())

	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	Expect(os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0600)).To(Succeed())
	Expect(os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600)).To(Succeed())

	rootCAs := x509.NewCertPool()
	rootCAs.AddCert(cert)

	return certFile, keyFile, rootCAs
}
