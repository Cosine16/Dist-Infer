package main

import (
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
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
	server := &http.Server{
		Addr:              cfg.ListenAddress,
		Handler:           scheduler.NewHandler(cfg, logger),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      cfg.ExecutionTimeout.Duration + writeTimeoutSlack,
		IdleTimeout:       idleTimeout,
	}
	logger.Info("scheduler starting", "listen_address", cfg.ListenAddress, "model_count", len(cfg.Models))
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("scheduler stopped", "error", err)
		os.Exit(1)
	}
}
