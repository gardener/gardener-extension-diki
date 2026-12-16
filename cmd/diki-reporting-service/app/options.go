// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"errors"
	"fmt"
	"os"

	"github.com/gardener/gardener/cmd/utils/initrun"
	"github.com/spf13/pflag"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"

	reportingservicev1alpha1 "github.com/gardener/gardener-extension-diki/pkg/apis/reportingservice/v1alpha1"
	"github.com/gardener/gardener-extension-diki/pkg/apis/reportingservice/v1alpha1/validation"
)

var configDecoder runtime.Decoder

func init() {
	configScheme := runtime.NewScheme()
	utilruntime.Must(reportingservicev1alpha1.AddToScheme(configScheme))
	// Unknown and duplicate fields are rejected, so that misspelled settings are not silently ignored.
	configDecoder = serializer.NewCodecFactory(configScheme, serializer.EnableStrict).UniversalDecoder(reportingservicev1alpha1.SchemeGroupVersion)
}

type options struct {
	configFile string
	config     *reportingservicev1alpha1.ReportingServiceConfiguration
}

var _ initrun.Options = &options{}

func (o *options) addFlags(fs *pflag.FlagSet) {
	fs.StringVar(&o.configFile, "config", o.configFile, "Path to the configuration file.")
}

// Complete reads and decodes the configuration file.
func (o *options) Complete() error {
	if len(o.configFile) == 0 {
		return errors.New("missing config file")
	}

	data, err := os.ReadFile(o.configFile)
	if err != nil {
		return fmt.Errorf("error reading config file: %w", err)
	}

	o.config = &reportingservicev1alpha1.ReportingServiceConfiguration{}
	if err := runtime.DecodeInto(configDecoder, data, o.config); err != nil {
		return fmt.Errorf("error decoding config: %w", err)
	}

	return nil
}

// Validate validates the configuration.
func (o *options) Validate() error {
	if errs := validation.ValidateReportingServiceConfiguration(o.config); len(errs) > 0 {
		return errs.ToAggregate()
	}

	return nil
}

// LogConfig returns the logging configuration.
func (o *options) LogConfig() (string, string) {
	return o.config.Log.Level, o.config.Log.Format
}
