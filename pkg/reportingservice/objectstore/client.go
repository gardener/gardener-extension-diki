// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package objectstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	awscredentials "github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/go-logr/logr"

	reportingservicev1alpha1 "github.com/gardener/gardener-extension-diki/pkg/apis/reportingservice/v1alpha1"
	"github.com/gardener/gardener-extension-diki/pkg/reportingservice/objectstore/credentials"
)

const (
	// roleSessionName is the session name of assumed roles. It is visible in CloudTrail and in the assumed-role ARN.
	roleSessionName = "diki-reporting-service"
	// credentialsReloadInterval is the interval in which the credentials file is checked for changes.
	credentialsReloadInterval = 10 * time.Second
	// responseHeaderTimeout limits waiting for response headers, but not uploads or reading response bodies.
	responseHeaderTimeout = 30 * time.Second
)

// Client gives access to the S3-compatible object store.
//
// The client is built only from the service configuration and the credentials file. It never uses AWS_* environment
// variables, ~/.aws files, container credential endpoints or instance metadata.
type Client struct {
	// Bucket is the bucket in which the reports are stored.
	Bucket string

	log        logr.Logger
	cfg        reportingservicev1alpha1.S3Configuration
	httpClient aws.HTTPClient
	// s3 is the current client of the S3 API. It is replaced when the static credentials change.
	s3 atomic.Pointer[s3.Client]
	// credentialsFileContent and credentials are the last valid content of the credentials file and the credentials
	// parsed from it. They are only accessed by New and the reload loop.
	credentialsFileContent []byte
	credentials            *credentials.Credentials
}

// New creates a new Client. It returns an error if the credentials file is invalid or does not fit the configuration.
func New(log logr.Logger, cfg reportingservicev1alpha1.S3Configuration) (*Client, error) {
	return newClient(log, cfg, newHTTPClient())
}

func newClient(log logr.Logger, cfg reportingservicev1alpha1.S3Configuration, httpClient aws.HTTPClient) (*Client, error) {
	// The content is only used to detect changes of the credentials file, the file is parsed by credentials.LoadFile.
	content, err := os.ReadFile(cfg.CredentialsFile)
	if err != nil {
		return nil, fmt.Errorf("failed to read credentials file: %w", err)
	}
	creds, err := credentials.LoadFile(cfg.CredentialsFile)
	if err != nil {
		return nil, fmt.Errorf("invalid credentials file %q: %w", cfg.CredentialsFile, err)
	}
	if err := creds.CheckTokenFile(); err != nil {
		return nil, fmt.Errorf("invalid credentials file %q: %w", cfg.CredentialsFile, err)
	}
	if err := validateCredentialsForConfig(creds, cfg); err != nil {
		return nil, err
	}

	c := &Client{
		Bucket:                 cfg.Bucket,
		log:                    log,
		cfg:                    *cfg.DeepCopy(),
		httpClient:             httpClient,
		credentialsFileContent: content,
		credentials:            creds,
	}
	c.s3.Store(c.newS3Client(creds))

	return c, nil
}

// S3 returns the client of the S3 API. The client is replaced when the static credentials change, so S3 must be called
// for every operation instead of storing the returned client.
// Callers must set a deadline on the context of every operation.
func (c *Client) S3() *s3.Client {
	return c.s3.Load()
}

// newHTTPClient creates the default HTTP client with a timeout for response headers.
func newHTTPClient() *awshttp.BuildableClient {
	return awshttp.NewBuildableClient().WithTransportOptions(func(transport *http.Transport) {
		transport.ResponseHeaderTimeout = responseHeaderTimeout
	})
}

// newS3Client creates a client of the S3 API which uses the given credentials.
func (c *Client) newS3Client(creds *credentials.Credentials) *s3.Client {
	// The configuration is created explicitly instead of with config.LoadDefaultConfig, which is the part of the SDK
	// that reads AWS_* environment variables and ~/.aws files.
	awsConfig := aws.Config{
		Region:     c.cfg.Region,
		HTTPClient: c.httpClient,
	}

	if creds.Static != nil {
		awsConfig.Credentials = awscredentials.NewStaticCredentialsProvider(creds.Static.AccessKeyID, creds.Static.SecretAccessKey, "")
	} else {
		stsClient := sts.NewFromConfig(awsConfig, func(stsOptions *sts.Options) {
			stsOptions.BaseEndpoint = c.cfg.STSEndpoint
		})
		awsConfig.Credentials = aws.NewCredentialsCache(stscreds.NewWebIdentityRoleProvider(
			stsClient,
			creds.WebIdentity.RoleARN,
			stscreds.IdentityTokenFile(creds.WebIdentity.TokenFile),
			func(webIdentityOptions *stscreds.WebIdentityRoleOptions) {
				webIdentityOptions.RoleSessionName = roleSessionName
			},
		))
	}

	return s3.NewFromConfig(awsConfig, func(s3Options *s3.Options) {
		if c.cfg.Endpoint != nil {
			s3Options.BaseEndpoint = c.cfg.Endpoint
			s3Options.UsePathStyle = true
			// S3-compatible object stores often do not support the checksum trailers sent by default.
			s3Options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
			s3Options.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		}
	})
}

// Start checks the credentials file for changes until ctx is cancelled. Changed static credentials are used without a
// restart. An invalid change is rejected and the current credentials are kept.
func (c *Client) Start(ctx context.Context) error {
	ticker := time.NewTicker(credentialsReloadInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			c.reloadCredentials()
		}
	}
}

func (c *Client) reloadCredentials() {
	content, err := os.ReadFile(c.cfg.CredentialsFile)
	if err != nil {
		c.log.Error(err, "Failed to read credentials file, keeping the current credentials")
		return
	}
	if bytes.Equal(content, c.credentialsFileContent) {
		return
	}
	// The content is remembered also if it is invalid, so that the same error is logged only once.
	c.credentialsFileContent = content

	// TODO(AleksandarSavchev): Expose rejected changes and the time of the last successful reload as metrics once the
	// metrics endpoint is implemented (https://github.com/gardener/gardener-extension-diki/issues/68).
	creds, err := credentials.LoadFile(c.cfg.CredentialsFile)
	if err != nil {
		c.log.Error(err, "Rejected change of the credentials file, keeping the current credentials")
		return
	}

	switch {
	case creds.Static != nil && c.credentials.Static != nil:
		if *creds.Static != *c.credentials.Static {
			// A new S3 client is needed, because the SigV4 signer of an S3 client caches the derived signing key by access
			// key ID and day. It would keep signing with the previous secret if only the secret changed. Operations which
			// are in progress finish with the previous client.
			c.s3.Store(c.newS3Client(creds))
			c.credentials = creds
			c.log.Info("Reloaded object store credentials")
		}
	case creds.WebIdentity != nil && c.credentials.WebIdentity != nil && *creds.WebIdentity == *c.credentials.WebIdentity:
		// Only the formatting of the file changed.
	default:
		c.log.Error(errors.New("only changes of static credentials are applied without a restart"),
			"Rejected change of the credentials file, keeping the current credentials")
	}
}

func validateCredentialsForConfig(creds *credentials.Credentials, cfg reportingservicev1alpha1.S3Configuration) error {
	if creds.Static != nil && cfg.STSEndpoint != nil {
		return errors.New("objectStore.s3.stsEndpoint is only allowed with web identity credentials")
	}
	// Without an STS endpoint, the web identity token would be sent to AWS STS instead of the STS of the object store.
	if creds.WebIdentity != nil && cfg.Endpoint != nil && cfg.STSEndpoint == nil {
		return errors.New("objectStore.s3.stsEndpoint is required for web identity credentials when objectStore.s3.endpoint is set")
	}

	return nil
}
