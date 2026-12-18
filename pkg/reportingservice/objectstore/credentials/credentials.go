// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

// Package credentials loads and validates the object store credentials file of the diki-reporting-service.
//
// The file is an AWS shared config file. It is parsed by the AWS SDK, so that it is interpreted exactly like by the AWS
// CLI and other AWS tools, and a file which works with them can be reused. Only the [default] profile is used, and it
// must contain either static keys or a web identity and nothing else. Every other setting is rejected, so that the
// service never uses credentials other than the configured ones.
package credentials

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
)

const (
	profileName = "default"

	keyAccessKeyID          = "aws_access_key_id"
	keySecretAccessKey      = "aws_secret_access_key" // #nosec G101 -- This is the name of a key, not a credential.
	keyRoleARN              = "role_arn"
	keyWebIdentityTokenFile = "web_identity_token_file"
)

var (
	staticKeys      = []string{keyAccessKeyID, keySecretAccessKey}
	webIdentityKeys = []string{keyRoleARN, keyWebIdentityTokenFile}

	// roleARNRegex matches role ARNs of AWS (arn:aws:iam::123456789012:role/name) as well as of S3-compatible object
	// stores without accounts, e.g. MinIO (arn:minio:iam:::role/name).
	roleARNRegex = regexp.MustCompile(`^arn:[a-z][a-z0-9-]*:iam::[^:\s]*:role/\S+$`)
)

// Credentials are the object store credentials from the credentials file. Exactly one of the fields is set.
type Credentials struct {
	// Static contains static access keys.
	Static *Static
	// WebIdentity contains a role which is assumed with a web identity token.
	WebIdentity *WebIdentity
}

// Static contains static access keys.
type Static struct {
	// AccessKeyID is the access key ID.
	AccessKeyID string
	// SecretAccessKey is the secret access key.
	SecretAccessKey string
}

// WebIdentity contains a role which is assumed with a web identity token.
type WebIdentity struct {
	// RoleARN is the ARN of the role to assume.
	RoleARN string
	// TokenFile is the absolute path to the web identity token.
	TokenFile string
}

// LoadFile loads and validates the credentials file. It does not check whether the web identity token file exists, see
// CheckTokenFile.
//
// Like in the AWS CLI, other profiles and keys which the AWS SDK does not know are ignored. Settings of the [default]
// profile which the AWS SDK knows, e.g. region, credential_process or source_profile, are rejected.
func LoadFile(path string) (*Credentials, error) {
	profile, err := config.LoadSharedConfigProfile(context.Background(), profileName, func(o *config.LoadSharedConfigOptions) {
		o.ConfigFiles = []string{path}
		// Must not be nil, otherwise the SDK falls back to ~/.aws/credentials.
		o.CredentialsFiles = []string{}
	})
	if err != nil {
		return nil, fmt.Errorf("failed to load profile [%s]: %w", profileName, err)
	}

	return fromProfile(profile)
}

func fromProfile(profile config.SharedConfig) (*Credentials, error) {
	if unsupported := unsupportedSettings(profile); len(unsupported) > 0 {
		return nil, fmt.Errorf("profile [%s] contains unsupported settings (AWS SDK fields %s), only %s or %s are allowed",
			profileName, strings.Join(unsupported, ", "), strings.Join(staticKeys, " and "), strings.Join(webIdentityKeys, " and "))
	}

	var (
		static = Static{
			AccessKeyID:     profile.Credentials.AccessKeyID,
			SecretAccessKey: profile.Credentials.SecretAccessKey,
		}
		webIdentity = WebIdentity{
			RoleARN:   profile.RoleARN,
			TokenFile: profile.WebIdentityTokenFile,
		}
		hasStatic      = static != Static{}
		hasWebIdentity = webIdentity != WebIdentity{}
	)

	switch {
	case hasStatic && hasWebIdentity:
		return nil, fmt.Errorf("static credentials (%s) and web identity credentials (%s) must not be combined",
			strings.Join(staticKeys, ", "), strings.Join(webIdentityKeys, ", "))
	case hasStatic:
		// The AWS SDK already rejects incomplete static credentials.
		return &Credentials{Static: &static}, nil
	case hasWebIdentity:
		return validateWebIdentity(webIdentity)
	default:
		return nil, fmt.Errorf("either %s or %s must be set", strings.Join(staticKeys, " and "), strings.Join(webIdentityKeys, " and "))
	}
}

// validateWebIdentity validates web identity credentials. The AWS SDK already rejects a token file without a role ARN.
func validateWebIdentity(webIdentity WebIdentity) (*Credentials, error) {
	var errs []error
	if !roleARNRegex.MatchString(webIdentity.RoleARN) {
		errs = append(errs, fmt.Errorf("%s %q is not a role ARN of the form arn:<partition>:iam::<account>:role/<name>", keyRoleARN, webIdentity.RoleARN))
	}
	switch {
	case webIdentity.TokenFile == "":
		errs = append(errs, fmt.Errorf("%s must be set", keyWebIdentityTokenFile))
	case !filepath.IsAbs(webIdentity.TokenFile):
		errs = append(errs, fmt.Errorf("%s %q must be an absolute path", keyWebIdentityTokenFile, webIdentity.TokenFile))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return &Credentials{WebIdentity: &webIdentity}, nil
}

// CheckTokenFile checks that the web identity token file exists and is not empty. It does nothing for static
// credentials.
func (c *Credentials) CheckTokenFile() error {
	if c.WebIdentity == nil {
		return nil
	}

	info, err := os.Stat(c.WebIdentity.TokenFile)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", keyWebIdentityTokenFile, err)
	}
	if info.Size() == 0 {
		return fmt.Errorf("%s %q is empty", keyWebIdentityTokenFile, c.WebIdentity.TokenFile)
	}

	return nil
}

// unsupportedSettings returns the names of all fields of the profile which are set, except for the supported
// credentials. Since every field is checked, settings which are added in future versions of the AWS SDK are rejected
// as well. Only names are returned, never values, as they might be secrets.
func unsupportedSettings(profile config.SharedConfig) []string {
	credentials := profile.Credentials
	credentials.AccessKeyID = ""
	credentials.SecretAccessKey = ""
	// Source describes where the SDK found the static credentials, it is not a setting.
	credentials.Source = ""

	profile.Profile = ""
	profile.RoleARN = ""
	profile.WebIdentityTokenFile = ""
	profile.Credentials = aws.Credentials{}

	return append(setFields(profile, ""), setFields(credentials, "Credentials.")...)
}

// setFields returns the names of all fields of the struct which are not zero.
func setFields(object any, prefix string) []string {
	var (
		value = reflect.ValueOf(object)
		names []string
	)
	for i := range value.NumField() {
		if !value.Field(i).IsZero() {
			names = append(names, prefix+value.Type().Field(i).Name)
		}
	}

	return names
}
