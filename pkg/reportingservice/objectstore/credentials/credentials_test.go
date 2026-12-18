// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package credentials_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/gardener/gardener-extension-diki/pkg/reportingservice/objectstore/credentials"
)

var _ = Describe("Credentials", func() {
	Describe("#LoadFile", func() {
		var file string

		BeforeEach(func() {
			file = filepath.Join(GinkgoT().TempDir(), "credentials")
		})

		load := func(content string) (*Credentials, error) {
			Expect(os.WriteFile(file, []byte(content), 0600)).To(Succeed())
			return LoadFile(file)
		}

		DescribeTable("should load static credentials",
			func(content string) {
				creds, err := load(content)

				Expect(err).NotTo(HaveOccurred())
				Expect(creds).To(Equal(&Credentials{Static: &Static{AccessKeyID: "access-key-id", SecretAccessKey: "secret-access-key"}}))
			},
			Entry("simple file", "[default]\naws_access_key_id = access-key-id\naws_secret_access_key = secret-access-key\n"),
			Entry("comments, CRLF and whitespace", "# comment\r\n; comment\r\n\r\n[default]\r\naws_access_key_id=access-key-id\r\n  aws_secret_access_key = secret-access-key \r\n"),
			Entry("inline comments", "[default] # comment\naws_access_key_id = access-key-id # comment\naws_secret_access_key = secret-access-key ; comment\n"),
			Entry("profile default section of config files", "[profile default]\naws_access_key_id = access-key-id\naws_secret_access_key = secret-access-key\n"),
			Entry("other profiles, which are ignored", "[profile other]\nregion = eu-west-1\ncredential_process = /bin/creds\n[default]\naws_access_key_id = access-key-id\naws_secret_access_key = secret-access-key\n[other]\naws_session_token = token\n"),
			Entry("keys unknown to the AWS SDK, which are ignored", "[default]\naws_access_key_id = access-key-id\naws_secret_access_key = secret-access-key\noutput = json\n"),
		)

		It("should keep # and ; inside values", func() {
			creds, err := load("[default]\naws_access_key_id = a#b\naws_secret_access_key = c;d\n")

			Expect(err).NotTo(HaveOccurred())
			Expect(creds).To(Equal(&Credentials{Static: &Static{AccessKeyID: "a#b", SecretAccessKey: "c;d"}}))
		})

		DescribeTable("should load web identity credentials",
			func(roleARN string) {
				creds, err := load("[default]\nrole_arn = " + roleARN + "\nweb_identity_token_file = /var/run/secrets/token\n")

				Expect(err).NotTo(HaveOccurred())
				Expect(creds).To(Equal(&Credentials{WebIdentity: &WebIdentity{RoleARN: roleARN, TokenFile: "/var/run/secrets/token"}})) // #nosec G101 -- This is a file path, not a credential.
			},
			Entry("AWS role", "arn:aws:iam::123456789012:role/diki-reporting-service"),
			Entry("AWS role with path", "arn:aws-cn:iam::123456789012:role/path/diki-reporting-service"),
			Entry("role without account", "arn:minio:iam:::role/diki-reporting-service"),
		)

		DescribeTable("should reject invalid credentials files",
			func(content, expectedError string) {
				_, err := load(content)

				Expect(err).To(MatchError(ContainSubstring(expectedError)))
			},
			Entry("empty file", "", "failed to load profile [default]"),
			Entry("no default profile", "[profile other]\naws_access_key_id = a\naws_secret_access_key = b\n", "failed to load profile [default]"),
			Entry("region", "[default]\naws_access_key_id = a\naws_secret_access_key = b\nregion = eu-west-1\n", "unsupported settings (AWS SDK fields Region)"),
			Entry("several unsupported settings", "[default]\naws_access_key_id = a\naws_secret_access_key = b\nregion = eu-west-1\nretry_mode = standard\n", "AWS SDK fields Region, RetryMode)"),
			Entry("session token", "[default]\naws_access_key_id = a\naws_secret_access_key = b\naws_session_token = c\n", "AWS SDK fields Credentials.SessionToken)"),
			Entry("credential process", "[default]\ncredential_process = /bin/creds\n", "AWS SDK fields CredentialProcess)"),
			Entry("credential source", "[default]\nrole_arn = arn:aws:iam::123456789012:role/r\ncredential_source = Ec2InstanceMetadata\n", "AWS SDK fields CredentialSource)"),
			Entry("source profile", "[default]\nrole_arn = arn:aws:iam::123456789012:role/r\nsource_profile = other\n[profile other]\naws_access_key_id = a\naws_secret_access_key = b\n", "AWS SDK fields SourceProfileName, Source)"),
			Entry("role session name", "[default]\nrole_arn = arn:aws:iam::123456789012:role/r\nweb_identity_token_file = /token\nrole_session_name = other\n", "AWS SDK fields RoleSessionName)"),
			Entry("SSO", "[default]\nsso_session = my-sso\nsso_account_id = 123456789012\nsso_role_name = r\n[sso-session my-sso]\nsso_region = eu-west-1\nsso_start_url = https://example.com/start\n", "unsupported settings"),
			Entry("static and web identity credentials", "[default]\naws_access_key_id = a\naws_secret_access_key = b\nrole_arn = arn:aws:iam::123456789012:role/r\nweb_identity_token_file = /token\n", "must not be combined"),
			Entry("no credentials", "[default]\n", "either aws_access_key_id and aws_secret_access_key or role_arn and web_identity_token_file must be set"),
			Entry("incomplete static credentials", "[default]\naws_access_key_id = a\n", "partial credentials found for profile default"),
			Entry("empty static credential", "[default]\naws_access_key_id = a\naws_secret_access_key =\n", "either aws_access_key_id and aws_secret_access_key or role_arn and web_identity_token_file must be set"),
			Entry("role ARN without token file", "[default]\nrole_arn = arn:aws:iam::123456789012:role/r\n", "web_identity_token_file must be set"),
			Entry("token file without role ARN", "[default]\nweb_identity_token_file = /token\n", "credential type web_identity_token_file requires role_arn"),
			Entry("invalid role ARN", "[default]\nrole_arn = arn:aws:iam::123456789012:user/u\nweb_identity_token_file = /token\n", `role_arn "arn:aws:iam::123456789012:user/u" is not a role ARN`),
			Entry("relative token file", "[default]\nrole_arn = arn:aws:iam::123456789012:role/r\nweb_identity_token_file = token\n", `web_identity_token_file "token" must be an absolute path`),
		)

		It("should fail if the file does not exist", func() {
			_, err := LoadFile(filepath.Join(GinkgoT().TempDir(), "missing"))

			Expect(err).To(MatchError(ContainSubstring("failed to load profile [default]")))
		})

		DescribeTable("should not include secret values in errors",
			func(content string) {
				_, err := load(content)

				Expect(err).To(HaveOccurred())
				Expect(err.Error()).NotTo(ContainSubstring("very-secret"))
			},
			Entry("unsupported setting", "[default]\naws_access_key_id = a\naws_secret_access_key = very-secret\nregion = eu-west-1\n"),
			Entry("session token", "[default]\naws_access_key_id = a\naws_secret_access_key = b\naws_session_token = very-secret\n"),
			Entry("partial credentials", "[default]\naws_secret_access_key = very-secret\n"),
			Entry("combined credentials", "[default]\naws_access_key_id = a\naws_secret_access_key = very-secret\nrole_arn = arn:aws:iam::123456789012:role/r\nweb_identity_token_file = /token\n"),
		)
	})

	Describe("#CheckTokenFile", func() {
		var tokenFile string

		BeforeEach(func() {
			tokenFile = filepath.Join(GinkgoT().TempDir(), "token")
		})

		It("should succeed if the token file is not empty", func() {
			Expect(os.WriteFile(tokenFile, []byte("token"), 0600)).To(Succeed())

			Expect((&Credentials{WebIdentity: &WebIdentity{TokenFile: tokenFile}}).CheckTokenFile()).To(Succeed())
		})

		It("should fail if the token file does not exist", func() {
			Expect((&Credentials{WebIdentity: &WebIdentity{TokenFile: tokenFile}}).CheckTokenFile()).To(MatchError(ContainSubstring("no such file or directory")))
		})

		It("should fail if the token file is empty", func() {
			Expect(os.WriteFile(tokenFile, nil, 0600)).To(Succeed())

			Expect((&Credentials{WebIdentity: &WebIdentity{TokenFile: tokenFile}}).CheckTokenFile()).To(MatchError(ContainSubstring("is empty")))
		})

		It("should do nothing for static credentials", func() {
			Expect((&Credentials{Static: &Static{}}).CheckTokenFile()).To(Succeed())
		})
	})
})
