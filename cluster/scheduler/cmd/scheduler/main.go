package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/scheduler"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeoutSlack = 15 * time.Second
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

	// Health probing runs only under this main-owned cancellable lifecycle;
	// when the server stops, polling is canceled and awaited before exit.
	checker := scheduler.NewHealthChecker(cfg)
	healthCtx, stopHealth := context.WithCancel(context.Background())
	var healthWG sync.WaitGroup
	healthWG.Add(1)
	go func() {
		defer healthWG.Done()
		checker.Run(healthCtx)
	}()

	server := &http.Server{
		Addr:              cfg.ListenAddress,
		Handler:           scheduler.NewHandler(cfg, checker, logger),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      cfg.ExecutionTimeout.Duration + writeTimeoutSlack,
		IdleTimeout:       idleTimeout,
	}
	logger.Info("scheduler starting", "listen_address", cfg.ListenAddress, "model_count", len(cfg.Models))
	err = server.ListenAndServe()
	stopHealth()
	healthWG.Wait()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("scheduler stopped", "error", err)
		os.Exit(1)
	}
}
