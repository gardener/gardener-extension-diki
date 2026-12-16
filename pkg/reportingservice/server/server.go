// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/go-logr/logr"
	"golang.org/x/sync/errgroup"
	"sigs.k8s.io/controller-runtime/pkg/certwatcher"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
)

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 30 * time.Second

	// The API server reads and writes complete reports, which can be large.
	// Both deadlines start when the request is read, so the write timeout also covers storing the report.
	apiReadTimeout  = 2 * time.Minute
	apiWriteTimeout = 3 * time.Minute

	healthReadTimeout  = 30 * time.Second
	healthWriteTimeout = 30 * time.Second
)

// Options are the options of a Server.
type Options struct {
	// APIBindAddress is the TCP address of the API server.
	APIBindAddress string
	// TLS contains the server certificate of the API server.
	TLS TLSOptions
	// HealthBindAddress is the TCP address of the health server.
	HealthBindAddress string
}

// TLSOptions contains the paths to the server certificate and its private key.
type TLSOptions struct {
	// CertFile is the path to the server certificate.
	CertFile string
	// KeyFile is the path to the private key of the server certificate.
	KeyFile string
}

// Server runs the API server, which serves the ingest and retrieve endpoints over TLS, and the health server, which
// serves /healthz and /readyz over plain HTTP.
type Server struct {
	log          logr.Logger
	opts         Options
	apiMux       *http.ServeMux
	readyzChecks map[string]healthz.Checker
	apiServing   atomic.Bool
}

// New creates a new Server.
func New(log logr.Logger, opts Options) *Server {
	s := &Server{
		log:          log,
		opts:         opts,
		apiMux:       http.NewServeMux(),
		readyzChecks: map[string]healthz.Checker{},
	}
	s.readyzChecks["api-server"] = s.checkAPIServing

	return s
}

// Handle registers the handler for the given pattern on the API server. Handle must be called before Start.
func (s *Server) Handle(pattern string, handler http.Handler) {
	s.apiMux.Handle(pattern, handler)
}

// AddReadyzCheck adds a check to the /readyz endpoint. AddReadyzCheck must be called before Start.
// TODO(AleksandarSavchev): Add a readyz check for the sync of the Project informer, e.g. with
// gardenerhealthz.NewCacheSyncHealthz, once retrieve authorization is implemented (https://github.com/gardener/gardener-extension-diki/issues/66).
func (s *Server) AddReadyzCheck(name string, check healthz.Checker) error {
	if _, ok := s.readyzChecks[name]; ok {
		return fmt.Errorf("readyz check %q already exists", name)
	}

	s.readyzChecks[name] = check
	return nil
}

// Start starts the API and health servers. It blocks until ctx is cancelled or one of the servers fails, and shuts
// both servers down gracefully before returning.
func (s *Server) Start(ctx context.Context) error {
	certWatcher, err := certwatcher.New(s.opts.TLS.CertFile, s.opts.TLS.KeyFile)
	if err != nil {
		return fmt.Errorf("failed to load TLS certificate: %w", err)
	}

	var listenConfig net.ListenConfig
	apiListener, err := listenConfig.Listen(ctx, "tcp", s.opts.APIBindAddress)
	if err != nil {
		return fmt.Errorf("failed to listen on API bind address %q: %w", s.opts.APIBindAddress, err)
	}
	healthListener, err := listenConfig.Listen(ctx, "tcp", s.opts.HealthBindAddress)
	if err != nil {
		return errors.Join(fmt.Errorf("failed to listen on health bind address %q: %w", s.opts.HealthBindAddress, err), apiListener.Close())
	}

	apiServer := &http.Server{
		Handler: s.apiMux,
		TLSConfig: &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: certWatcher.GetCertificate,
		},
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       apiReadTimeout,
		WriteTimeout:      apiWriteTimeout,
		IdleTimeout:       idleTimeout,
	}
	healthServer := &http.Server{
		Handler:           s.healthHandler(),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       healthReadTimeout,
		WriteTimeout:      healthWriteTimeout,
		IdleTimeout:       idleTimeout,
	}

	// Set before the goroutines start, so that it cannot overwrite the false stored on shutdown.
	s.apiServing.Store(true)

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return certWatcher.Start(gctx)
	})
	g.Go(func() error {
		s.log.Info("Starting API server", "address", apiListener.Addr().String())
		return ignoreServerClosed(apiServer.ServeTLS(apiListener, "", ""))
	})
	g.Go(func() error {
		s.log.Info("Starting health server", "address", healthListener.Addr().String())
		return ignoreServerClosed(healthServer.Serve(healthListener))
	})
	g.Go(func() error {
		<-gctx.Done()
		s.apiServing.Store(false)

		s.log.Info("Shutting down servers")
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()

		return errors.Join(apiServer.Shutdown(shutdownCtx), healthServer.Shutdown(shutdownCtx))
	})

	return g.Wait()
}

func (s *Server) healthHandler() http.Handler {
	var (
		mux    = http.NewServeMux()
		livez  = &healthz.Handler{Checks: map[string]healthz.Checker{"ping": healthz.Ping}}
		readyz = &healthz.Handler{Checks: maps.Clone(s.readyzChecks)}
	)

	// healthz.Handler serves the result of all checks on its root path.
	mux.Handle("GET /healthz", http.StripPrefix("/healthz", livez))
	mux.Handle("GET /readyz", http.StripPrefix("/readyz", readyz))

	return mux
}

func (s *Server) checkAPIServing(_ *http.Request) error {
	if !s.apiServing.Load() {
		return errors.New("API server is not serving")
	}

	return nil
}

func ignoreServerClosed(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}

	return err
}
