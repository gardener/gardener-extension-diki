// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package objectstore_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/utils/ptr"

	reportingservicev1alpha1 "github.com/gardener/gardener-extension-diki/pkg/apis/reportingservice/v1alpha1"
	. "github.com/gardener/gardener-extension-diki/pkg/reportingservice/objectstore"
)

const assumeRoleWithWebIdentityResponse = `<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/">
  <AssumeRoleWithWebIdentityResult>
    <Credentials>
      <AccessKeyId>ASSUMEDROLEKEY</AccessKeyId>
      <SecretAccessKey>assumed-role-secret</SecretAccessKey>
      <SessionToken>assumed-role-session-token</SessionToken>
      <Expiration>2099-01-01T00:00:00Z</Expiration>
    </Credentials>
  </AssumeRoleWithWebIdentityResult>
</AssumeRoleWithWebIdentityResponse>`

var _ = Describe("Client", func() {
	var (
		ctx             context.Context
		dir             string
		credentialsFile string
		httpClient      *fakeHTTPClient
		cfg             reportingservicev1alpha1.S3Configuration
	)

	writeCredentials := func(content string) {
		Expect(os.WriteFile(credentialsFile, []byte(content), 0600)).To(Succeed())
	}

	staticCredentialsWithSecret := func(accessKeyID, secretAccessKey string) string {
		return "[default]\naws_access_key_id = " + accessKeyID + "\naws_secret_access_key = " + secretAccessKey + "\n"
	}

	staticCredentials := func(accessKeyID string) string {
		return staticCredentialsWithSecret(accessKeyID, "secret-"+accessKeyID)
	}

	headBucket := func(c *Client) {
		_, err := c.S3().HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(c.Bucket)})
		Expect(err).NotTo(HaveOccurred())
	}

	BeforeEach(func() {
		ctx = context.Background()
		dir = GinkgoT().TempDir()
		credentialsFile = filepath.Join(dir, "credentials")
		httpClient = &fakeHTTPClient{}
		cfg = reportingservicev1alpha1.S3Configuration{
			Bucket:          "diki-reports",
			Region:          "eu-west-1",
			CredentialsFile: credentialsFile,
		}

		// None of these must have an effect on the client.
		envCredentialsFile := filepath.Join(dir, "env-credentials")
		Expect(os.WriteFile(envCredentialsFile, []byte(staticCredentials("FROMENVFILE")), 0600)).To(Succeed())
		for key, value := range map[string]string{
			"AWS_ACCESS_KEY_ID":           "FROMENV",
			"AWS_SECRET_ACCESS_KEY":       "secret-from-env",
			"AWS_SESSION_TOKEN":           "session-token-from-env",
			"AWS_REGION":                  "us-west-2",
			"AWS_DEFAULT_REGION":          "us-west-2",
			"AWS_PROFILE":                 "from-env",
			"AWS_ENDPOINT_URL":            "https://endpoint.from-env.example.com",
			"AWS_ENDPOINT_URL_S3":         "https://s3.from-env.example.com",
			"AWS_ENDPOINT_URL_STS":        "https://sts.from-env.example.com",
			"AWS_ROLE_ARN":                "arn:aws:iam::123456789012:role/from-env",
			"AWS_WEB_IDENTITY_TOKEN_FILE": envCredentialsFile,
			"AWS_CONFIG_FILE":             envCredentialsFile,
			"AWS_SHARED_CREDENTIALS_FILE": envCredentialsFile,
		} {
			GinkgoT().Setenv(key, value)
		}
	})

	Context("static credentials", func() {
		BeforeEach(func() {
			writeCredentials(staticCredentials("STATICKEY"))
		})

		It("should use only the configured credentials, region and endpoint", func() {
			cfg.Endpoint = ptr.To("https://s3.example.com")

			c, err := NewWithHTTPClient(logr.Discard(), cfg, httpClient)
			Expect(err).NotTo(HaveOccurred())
			headBucket(c)

			Expect(httpClient.requests()).To(ConsistOf(SatisfyAll(
				HaveField("URL.Host", "s3.example.com"),
				HaveField("URL.Path", "/diki-reports"),
				HaveField("Authorization", ContainSubstring("Credential=STATICKEY/")),
				HaveField("Authorization", ContainSubstring("/eu-west-1/s3/aws4_request")),
				HaveField("SecurityToken", BeEmpty()),
			)))
		})

		It("should use the AWS S3 endpoint of the configured region if no endpoint is configured", func() {
			c, err := NewWithHTTPClient(logr.Discard(), cfg, httpClient)
			Expect(err).NotTo(HaveOccurred())
			headBucket(c)

			Expect(httpClient.requests()).To(ConsistOf(SatisfyAll(
				HaveField("URL.Host", "diki-reports.s3.eu-west-1.amazonaws.com"),
				HaveField("Authorization", ContainSubstring("Credential=STATICKEY/")),
			)))
		})

		It("should reject an STS endpoint", func() {
			cfg.STSEndpoint = ptr.To("https://sts.example.com")

			_, err := NewWithHTTPClient(logr.Discard(), cfg, httpClient)
			Expect(err).To(MatchError("objectStore.s3.stsEndpoint is only allowed with web identity credentials"))
		})

		Describe("reloading the credentials", func() {
			var c *Client

			BeforeEach(func() {
				var err error
				c, err = NewWithHTTPClient(logr.Discard(), cfg, httpClient)
				Expect(err).NotTo(HaveOccurred())
			})

			It("should use changed static credentials", func() {
				headBucket(c)
				writeCredentials(staticCredentials("CHANGEDKEY"))
				c.ReloadCredentials()
				headBucket(c)

				requests := httpClient.requests()
				Expect(requests).To(HaveLen(2))
				Expect(requests[0].Authorization).To(Equal(expectedAuthorization(requests[0], "STATICKEY", "secret-STATICKEY", cfg.Region)))
				Expect(requests[1].Authorization).To(Equal(expectedAuthorization(requests[1], "CHANGEDKEY", "secret-CHANGEDKEY", cfg.Region)))
			})

			// The SigV4 signer of an S3 client caches the derived signing key by access key ID and day, so a changed secret
			// of the same access key ID is only used by a new S3 client.
			It("should use a changed secret of the same access key ID", func() {
				headBucket(c)
				writeCredentials(staticCredentialsWithSecret("STATICKEY", "rotated-secret"))
				c.ReloadCredentials()
				headBucket(c)

				requests := httpClient.requests()
				Expect(requests).To(HaveLen(2))
				Expect(requests[0].Authorization).To(Equal(expectedAuthorization(requests[0], "STATICKEY", "secret-STATICKEY", cfg.Region)))
				Expect(requests[1].Authorization).To(Equal(expectedAuthorization(requests[1], "STATICKEY", "rotated-secret", cfg.Region)))
			})

			It("should keep the current credentials if the changed file is invalid", func() {
				writeCredentials(staticCredentials("CHANGEDKEY") + "region = eu-west-1\n")
				c.ReloadCredentials()
				headBucket(c)

				Expect(httpClient.requests()).To(ConsistOf(HaveField("Authorization", ContainSubstring("Credential=STATICKEY/"))))
			})

			It("should keep the current credentials if the credential type changes", func() {
				writeCredentials("[default]\nrole_arn = arn:aws:iam::123456789012:role/r\nweb_identity_token_file = /token\n")
				c.ReloadCredentials()
				headBucket(c)

				Expect(httpClient.requests()).To(ConsistOf(HaveField("Authorization", ContainSubstring("Credential=STATICKEY/"))))
			})
		})
	})

	Context("web identity credentials", func() {
		BeforeEach(func() {
			tokenFile := filepath.Join(dir, "token")
			Expect(os.WriteFile(tokenFile, []byte("service-account-token"), 0600)).To(Succeed())
			writeCredentials("[default]\nrole_arn = arn:minio:iam:::role/diki-reporting-service\nweb_identity_token_file = " + tokenFile + "\n")
		})

		It("should assume the role at the configured STS endpoint and use the temporary credentials", func() {
			cfg.Endpoint = ptr.To("https://s3.example.com")
			cfg.STSEndpoint = ptr.To("https://sts.example.com")

			c, err := NewWithHTTPClient(logr.Discard(), cfg, httpClient)
			Expect(err).NotTo(HaveOccurred())
			headBucket(c)

			Expect(httpClient.requests()).To(HaveExactElements(
				SatisfyAll(
					HaveField("URL.Host", "sts.example.com"),
					HaveField("Form", HaveKeyWithValue("Action", ConsistOf("AssumeRoleWithWebIdentity"))),
					HaveField("Form", HaveKeyWithValue("RoleArn", ConsistOf("arn:minio:iam:::role/diki-reporting-service"))),
					HaveField("Form", HaveKeyWithValue("RoleSessionName", ConsistOf("diki-reporting-service"))),
					HaveField("Form", HaveKeyWithValue("WebIdentityToken", ConsistOf("service-account-token"))),
				),
				SatisfyAll(
					HaveField("URL.Host", "s3.example.com"),
					HaveField("Authorization", ContainSubstring("Credential=ASSUMEDROLEKEY/")),
					HaveField("SecurityToken", "assumed-role-session-token"),
				),
			))
		})

		It("should require an STS endpoint if an endpoint is configured", func() {
			cfg.Endpoint = ptr.To("https://s3.example.com")

			_, err := NewWithHTTPClient(logr.Discard(), cfg, httpClient)
			Expect(err).To(MatchError("objectStore.s3.stsEndpoint is required for web identity credentials when objectStore.s3.endpoint is set"))
		})

		It("should fail if the token file does not exist", func() {
			writeCredentials("[default]\nrole_arn = arn:aws:iam::123456789012:role/r\nweb_identity_token_file = " + filepath.Join(dir, "missing") + "\n")

			_, err := NewWithHTTPClient(logr.Discard(), cfg, httpClient)
			Expect(err).To(MatchError(ContainSubstring("failed to read web_identity_token_file")))
		})
	})

	It("should limit the time to wait for response headers by default", func() {
		httpClient := NewHTTPClient()

		Expect(httpClient.GetTransport().ResponseHeaderTimeout).To(Equal(30 * time.Second))
		Expect(httpClient.GetTransport().TLSHandshakeTimeout).To(Equal(10 * time.Second))
		Expect(httpClient.GetDialer().Timeout).To(Equal(30 * time.Second))
		Expect(httpClient.GetTimeout()).To(BeZero())
	})

	It("should fail if the credentials file is invalid", func() {
		writeCredentials("[default]\ncredential_process = /bin/creds\n")

		_, err := NewWithHTTPClient(logr.Discard(), cfg, httpClient)
		Expect(err).To(MatchError(ContainSubstring("unsupported settings (AWS SDK fields CredentialProcess)")))
	})
})

type recordedRequest struct {
	Method        string
	Header        http.Header
	URL           *url.URL
	Authorization string
	SecurityToken string
	Form          url.Values
}

// fakeHTTPClient records all requests and answers them successfully, so that no request leaves the test.
type fakeHTTPClient struct {
	mu       sync.Mutex
	recorded []recordedRequest
}

func (f *fakeHTTPClient) Do(req *http.Request) (*http.Response, error) {
	recorded := recordedRequest{
		Method:        req.Method,
		Header:        req.Header.Clone(),
		URL:           req.URL,
		Authorization: req.Header.Get("Authorization"),
		SecurityToken: req.Header.Get("X-Amz-Security-Token"),
	}
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if recorded.Form, err = url.ParseQuery(string(body)); err != nil {
			return nil, err
		}
	}

	f.mu.Lock()
	f.recorded = append(f.recorded, recorded)
	f.mu.Unlock()

	var body string
	if recorded.Form.Get("Action") == "AssumeRoleWithWebIdentity" {
		body = assumeRoleWithWebIdentityResponse
	}

	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": []string{"text/xml"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}, nil
}

func (f *fakeHTTPClient) requests() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]recordedRequest(nil), f.recorded...)
}

// expectedAuthorization signs the recorded S3 request again with the given credentials and a new signer, which has no
// cached signing keys, and returns the resulting Authorization header.
func expectedAuthorization(recorded recordedRequest, accessKeyID, secretAccessKey, region string) string {
	signingTime, err := time.Parse("20060102T150405Z", recorded.Header.Get("X-Amz-Date"))
	Expect(err).NotTo(HaveOccurred())

	req, err := http.NewRequest(recorded.Method, recorded.URL.String(), nil)
	Expect(err).NotTo(HaveOccurred())
	req.Header = recorded.Header.Clone()
	req.Header.Del("Authorization")

	creds := aws.Credentials{AccessKeyID: accessKeyID, SecretAccessKey: secretAccessKey}
	Expect(v4.NewSigner().SignHTTP(context.Background(), creds, req, recorded.Header.Get("X-Amz-Content-Sha256"), "s3", region, signingTime)).To(Succeed())

	return req.Header.Get("Authorization")
}
