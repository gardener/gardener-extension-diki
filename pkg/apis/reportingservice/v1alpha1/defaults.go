// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"github.com/gardener/gardener/pkg/logger"
	"k8s.io/apimachinery/pkg/api/resource"
)

// SetDefaults_Log sets defaults for the Log object.
func SetDefaults_Log(obj *Log) {
	if len(obj.Level) == 0 {
		obj.Level = logger.InfoLevel
	}
	if len(obj.Format) == 0 {
		obj.Format = logger.FormatJSON
	}
}

// SetDefaults_APIServerConfiguration sets defaults for the APIServerConfiguration.
func SetDefaults_APIServerConfiguration(obj *APIServerConfiguration) {
	if len(obj.BindAddress) == 0 {
		obj.BindAddress = ":8443"
	}
}

// SetDefaults_HealthServerConfiguration sets defaults for the HealthServerConfiguration.
func SetDefaults_HealthServerConfiguration(obj *HealthServerConfiguration) {
	if len(obj.BindAddress) == 0 {
		obj.BindAddress = ":8080"
	}
}

// SetDefaults_IngestConfiguration sets defaults for the IngestConfiguration.
func SetDefaults_IngestConfiguration(obj *IngestConfiguration) {
	if obj.MaxReportSize == nil {
		maxReportSize := resource.MustParse("64Mi")
		obj.MaxReportSize = &maxReportSize
	}
}
