package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/discovery"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/transport"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/node/runtime"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	idleTimeout       = 60 * time.Second
)

func main() {
	configPath := flag.String("config", "", "path to the static JSON configuration")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if *configPath == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("configuration loading failed", "error", err)
		os.Exit(1)
	}

	// requestCtx is the application request context: every request context
	// derives from it through the server BaseContext below, so canceling it
	// aborts in-flight backend executions during a hard shutdown and client
	// cancellation keeps flowing from each incoming connection.
	requestCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	state := scheduler.NewDispatchState(cfg)
	registry := discovery.New(cfg, state)

	// Health probing runs only under this main-owned cancellable lifecycle;
	// when the server stops, polling is canceled and awaited before exit.
	healthCtx, stopHealth := context.WithCancel(context.Background())
	var healthWG sync.WaitGroup
	healthWG.Add(1)
	go func() {
		defer healthWG.Done()
		registry.Run(healthCtx)
	}()

	server := &http.Server{
		Addr:    cfg.ListenAddress,
		Handler: transport.Management(healthCtx, transport.NewHandler(cfg, state, registry, runtime.NewExecutor(cfg.ExecutionTimeout.Duration), logger), cfg.Monitor),
		// Bound every request lifetime by the application context without
		// per-request bookkeeping in the handler.
		BaseContext:       func(net.Listener) context.Context { return requestCtx },
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		// Include the optional debug hold before model queue and execution.
		// Configuration validation bounds the complete synchronous write budget.
		WriteTimeout: cfg.ServerWriteTimeout(),
		IdleTimeout:  idleTimeout,
	}

	// SIGINT (Ctrl+C on every platform) and SIGTERM (Unix) both start a
	// graceful drain; Windows delivers console Ctrl events as os.Interrupt.
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	serveErr := make(chan error, 1)
	go func() {
		if cert := os.Getenv("CLUSTER_TLS_CERT"); cert != "" {
			serveErr <- server.ListenAndServeTLS(cert, os.Getenv("CLUSTER_TLS_KEY"))
		} else {
			serveErr <- server.ListenAndServe()
		}
	}()
	logger.Info("scheduler starting", "listen_address", cfg.ListenAddress, "model_count", len(cfg.Models))

	select {
	case err := <-serveErr:
		stopHealth()
		healthWG.Wait()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("scheduler stopped", "error", err)
			os.Exit(1)
		}
		return
	case received := <-signals:
		logger.Info("shutdown signal received", "signal", received.String())
	}

	// Drain: stop admission and wake queued requests, stop health polling,
	// then give in-flight work the configured bound to finish.
	if drainScheduler(server, state, cancelRequests, stopHealth, &healthWG, cfg.ShutdownTimeout.Duration, signals) != 0 {
		logger.Error("scheduler shutdown exceeded its bound; in-flight requests were canceled")
		os.Exit(1)
	}
	logger.Info("scheduler stopped")
}

// drainScheduler runs the orderly shutdown lifecycle: admission stops and
// queued waiters are woken, health polling stops and is awaited, and the HTTP
// server gets up to timeout to drain. A second signal or an expired bound
// escalates to a hard stop — in-flight backend executions are canceled through
// the application request context and the server is closed. It returns 0 on a
// warm drain and 1 when a hard stop was needed, including when the shutdown
// deadline fires in the same instant its result is delivered.
func drainScheduler(server *http.Server, state *scheduler.DispatchState, cancelRequests context.CancelFunc, stopHealth context.CancelFunc, healthWG *sync.WaitGroup, timeout time.Duration, signals <-chan os.Signal) int {
	state.BeginShutdown()
	stopHealth()

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), timeout)
	defer cancelShutdown()
	shutdownDone := make(chan error, 1)
	go func() {
		shutdownDone <- server.Shutdown(shutdownCtx)
	}()

	// A second signal escalates to a hard stop. The done channel releases this
	// goroutine when the drain finished first, so it never leaks. The forced
	// flag is authoritative for the exit code: a racing Close can empty the
	// connection tracker fast enough that Shutdown still reports nil.
	escalationDone := make(chan struct{})
	defer close(escalationDone)
	var forced atomic.Bool
	go func() {
		select {
		case <-signals:
			forced.Store(true)
			cancelRequests()
			_ = server.Close()
		case <-escalationDone:
		}
	}()

	select {
	case err := <-shutdownDone:
		healthWG.Wait()
		if forced.Load() {
			return 1
		}
		if err == nil {
			return 0
		}
		// Shutdown failed — typically the deadline fired underneath it. Fall
		// through to the same hard stop as an expired bound.
		cancelRequests()
		_ = server.Close()
		return 1
	case <-shutdownCtx.Done():
		cancelRequests()
		_ = server.Close()
		<-shutdownDone
		healthWG.Wait()
		return 1
	}
}
