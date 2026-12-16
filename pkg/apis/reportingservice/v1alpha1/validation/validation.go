// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"

	"github.com/gardener/gardener/pkg/logger"
	"github.com/google/uuid"
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"

	reportingservicev1alpha1 "github.com/gardener/gardener-extension-diki/pkg/apis/reportingservice/v1alpha1"
)

// workloadIdentityNamespace is the only namespace in which gardenlets can request tokens for WorkloadIdentities
// referenced by their seed.
const workloadIdentityNamespace = "garden"

// ValidateReportingServiceConfiguration validates the given ReportingServiceConfiguration.
func ValidateReportingServiceConfiguration(cfg *reportingservicev1alpha1.ReportingServiceConfiguration) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, validateLog(&cfg.Log, field.NewPath("log"))...)
	allErrs = append(allErrs, validateServer(&cfg.Server, field.NewPath("server"))...)
	allErrs = append(allErrs, validateIngest(&cfg.Ingest, field.NewPath("ingest"))...)
	allErrs = append(allErrs, validateWorkloadIdentityAuth(&cfg.Auth.WorkloadIdentity, field.NewPath("auth", "workloadIdentity"))...)
	allErrs = append(allErrs, validateGardenAuth(&cfg.Auth.Garden, field.NewPath("auth", "garden"))...)
	allErrs = append(allErrs, validateS3(&cfg.ObjectStore.S3, field.NewPath("objectStore", "s3"))...)

	return allErrs
}

func validateLog(log *reportingservicev1alpha1.Log, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if len(log.Level) != 0 && !sets.New(logger.AllLogLevels...).Has(log.Level) {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("level"), log.Level, logger.AllLogLevels))
	}
	if len(log.Format) != 0 && !sets.New(logger.AllLogFormats...).Has(log.Format) {
		allErrs = append(allErrs, field.NotSupported(fldPath.Child("format"), log.Format, logger.AllLogFormats))
	}

	return allErrs
}

func validateServer(server *reportingservicev1alpha1.ServerConfiguration, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, validateBindAddress(server.API.BindAddress, fldPath.Child("api", "bindAddress"))...)
	if len(server.API.TLS.CertFile) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("api", "tls", "certFile"), "must be set"))
	}
	if len(server.API.TLS.KeyFile) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("api", "tls", "keyFile"), "must be set"))
	}

	allErrs = append(allErrs, validateBindAddress(server.Health.BindAddress, fldPath.Child("health", "bindAddress"))...)

	return allErrs
}

func validateBindAddress(address string, fldPath *field.Path) field.ErrorList {
	if len(address) == 0 {
		return field.ErrorList{field.Required(fldPath, "must be set")}
	}

	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return field.ErrorList{field.Invalid(fldPath, address, err.Error())}
	}

	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return field.ErrorList{field.Invalid(fldPath, address, "port must be a number between 1 and 65535")}
	}

	return nil
}

func validateIngest(ingest *reportingservicev1alpha1.IngestConfiguration, fldPath *field.Path) field.ErrorList {
	if ingest.MaxReportSize != nil && ingest.MaxReportSize.Sign() <= 0 {
		return field.ErrorList{field.Invalid(fldPath.Child("maxReportSize"), ingest.MaxReportSize.String(), "must be greater than 0")}
	}

	return nil
}

func validateWorkloadIdentityAuth(auth *reportingservicev1alpha1.WorkloadIdentityAuthConfiguration, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	allErrs = append(allErrs, validateURL(auth.Issuer, fldPath.Child("issuer"), "https")...)

	if len(auth.Audiences) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("audiences"), "at least one audience must be set"))
	}
	audiences := sets.New[string]()
	for i, audience := range auth.Audiences {
		idxPath := fldPath.Child("audiences").Index(i)
		switch {
		case len(audience) == 0:
			allErrs = append(allErrs, field.Required(idxPath, "must not be empty"))
		case audiences.Has(audience):
			allErrs = append(allErrs, field.Duplicate(idxPath, audience))
		default:
			audiences.Insert(audience)
		}
	}

	if len(auth.AllowedIdentities) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("allowedIdentities"), "at least one identity must be set"))
	}
	uids := sets.New[types.UID]()
	for i, identity := range auth.AllowedIdentities {
		idxPath := fldPath.Child("allowedIdentities").Index(i)

		if identity.Namespace != workloadIdentityNamespace {
			allErrs = append(allErrs, field.NotSupported(idxPath.Child("namespace"), identity.Namespace, []string{workloadIdentityNamespace}))
		}
		if len(identity.Name) == 0 {
			allErrs = append(allErrs, field.Required(idxPath.Child("name"), "must be set"))
		} else {
			for _, msg := range apivalidation.NameIsDNSSubdomain(identity.Name, false) {
				allErrs = append(allErrs, field.Invalid(idxPath.Child("name"), identity.Name, msg))
			}
		}
		switch {
		case len(identity.UID) == 0:
			allErrs = append(allErrs, field.Required(idxPath.Child("uid"), "must be set"))
		case !isCanonicalUUID(string(identity.UID)):
			allErrs = append(allErrs, field.Invalid(idxPath.Child("uid"), identity.UID, "must be a lowercase UUID in the form xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx"))
		case uids.Has(identity.UID):
			allErrs = append(allErrs, field.Duplicate(idxPath.Child("uid"), identity.UID))
		default:
			uids.Insert(identity.UID)
		}
	}

	return allErrs
}

// isCanonicalUUID returns whether s is a UUID in the form used for Kubernetes UIDs and the token claims.
func isCanonicalUUID(s string) bool {
	u, err := uuid.Parse(s)
	return err == nil && u.String() == s
}

func validateGardenAuth(auth *reportingservicev1alpha1.GardenAuthConfiguration, fldPath *field.Path) field.ErrorList {
	if len(auth.KubeconfigPath) == 0 {
		return field.ErrorList{field.Required(fldPath.Child("kubeconfigPath"), "must be set")}
	}

	return nil
}

func validateS3(s3 *reportingservicev1alpha1.S3Configuration, fldPath *field.Path) field.ErrorList {
	allErrs := field.ErrorList{}

	if len(s3.Bucket) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("bucket"), "must be set"))
	}
	if len(s3.Region) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("region"), "must be set"))
	}
	if len(s3.CredentialsFile) == 0 {
		allErrs = append(allErrs, field.Required(fldPath.Child("credentialsFile"), "must be set"))
	}
	if s3.Endpoint != nil {
		allErrs = append(allErrs, validateURL(*s3.Endpoint, fldPath.Child("endpoint"), "https")...)
	}
	if s3.STSEndpoint != nil {
		allErrs = append(allErrs, validateURL(*s3.STSEndpoint, fldPath.Child("stsEndpoint"), "https")...)
	}

	return allErrs
}

func validateURL(rawURL string, fldPath *field.Path, allowedSchemes ...string) field.ErrorList {
	if len(rawURL) == 0 {
		return field.ErrorList{field.Required(fldPath, "must be set")}
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return field.ErrorList{field.Invalid(fldPath, rawURL, err.Error())}
	}

	allErrs := field.ErrorList{}
	if !slices.Contains(allowedSchemes, u.Scheme) {
		allErrs = append(allErrs, field.Invalid(fldPath, rawURL, fmt.Sprintf("scheme must be one of %q", allowedSchemes)))
	}
	if len(u.Host) == 0 {
		allErrs = append(allErrs, field.Invalid(fldPath, rawURL, "must contain a host"))
	}
	if u.User != nil || len(u.RawQuery) != 0 || len(u.Fragment) != 0 {
		allErrs = append(allErrs, field.Invalid(fldPath, rawURL, "must not contain user info, query or fragment"))
	}

	return allErrs
}
