// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"

	"github.com/gardener/gardener/cmd/utils/initrun"
	"github.com/go-logr/logr"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
	"k8s.io/component-base/version/verflag"

	reportingservicev1alpha1 "github.com/gardener/gardener-extension-diki/pkg/apis/reportingservice/v1alpha1"
	"github.com/gardener/gardener-extension-diki/pkg/reportingservice/objectstore"
	"github.com/gardener/gardener-extension-diki/pkg/reportingservice/server"
)

// Name is the name of the diki-reporting-service.
const Name = "diki-reporting-service"

// NewCommand creates a new cobra.Command for running the diki-reporting-service.
func NewCommand() *cobra.Command {
	opts := &options{}

	cmd := &cobra.Command{
		Use:   Name,
		Short: "Launch the " + Name,
		Long:  "The " + Name + " stores diki compliance scan reports and serves them to authorized users.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			log, err := initrun.InitRun(cmd, opts, Name)
			if err != nil {
				return err
			}
			return run(cmd.Context(), log, opts.config)
		},
	}

	flags := cmd.Flags()
	verflag.AddFlags(flags)
	opts.addFlags(flags)

	return cmd
}

func run(ctx context.Context, log logr.Logger, cfg *reportingservicev1alpha1.ReportingServiceConfiguration) error {
	objectStore, err := objectstore.New(log.WithName("objectstore"), cfg.ObjectStore.S3)
	if err != nil {
		return fmt.Errorf("failed to create object store client: %w", err)
	}

	srv := server.New(log.WithName("server"), objectStore, server.Options{
		APIBindAddress: cfg.Server.API.BindAddress,
		TLS: server.TLSOptions{
			CertFile: cfg.Server.API.TLS.CertFile,
			KeyFile:  cfg.Server.API.TLS.KeyFile,
		},
		HealthBindAddress: cfg.Server.Health.BindAddress,
	})

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return objectStore.Start(gctx)
	})
	g.Go(func() error {
		return srv.Start(gctx)
	})

	return g.Wait()
}
