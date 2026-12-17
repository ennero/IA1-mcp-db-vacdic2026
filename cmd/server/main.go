// Punto de entrada del servidor MCP de Base de datos (Streamable HTTP + PostgreSQL por rol).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/auth"
	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/config"
	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/db"
	"github.com/ennero/IA1-mcp-db-vacdic2026/internal/mcpserver"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.LoadFromEnv(".env")
	if err != nil {
		logger.Error("error cargando configuración", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := db.NewManager(ctx, cfg, logger)
	if err != nil {
		logger.Error("error inicializando pools de PostgreSQL", "error", err)
		os.Exit(1)
	}
	defer store.Close()

	if err := store.Ping(ctx); err != nil {
		logger.Error("error verificando conexión inicial a PostgreSQL", "error", err)
		os.Exit(1)
	}

	validator := auth.NewValidator(cfg.JWTSecret, cfg.AllowedOrigins, logger)
	bundle := mcpserver.NewBundle(store, validator, logger)

	mux := http.NewServeMux()
	mux.Handle("/mcp", bundle.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := store.Ping(r.Context()); err != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "error"})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("servidor MCP Base de datos escuchando",
			"puerto", cfg.Port,
			"endpoint", "/mcp",
			"bd_host", cfg.DBHost,
			"bd_puerto", cfg.DBPort,
			"bd_nombre", cfg.DBName,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		logger.Error("fallo en servidor HTTP", "error", err)
		os.Exit(1)
	case <-ctx.Done():
		logger.Info("apagando servidor MCP Base de datos")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}
}
