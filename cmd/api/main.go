// Command api is the TeamBoard HTTP server.
//
//	@title                       TeamBoard API
//	@version                     1.0
//	@description                 Backend for TeamBoard, a collaborative Kanban board.
//	@BasePath                    /v1
//	@securityDefinitions.apikey  BearerAuth
//	@in                          header
//	@name                        Authorization
//	@description                 Type "Bearer " followed by the access token from /auth/login.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	_ "net/http/pprof" // registers /debug/pprof/* on http.DefaultServeMux
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wiz-jayyy/TeamBoard-be/internal/app"
	"github.com/wiz-jayyy/TeamBoard-be/internal/config"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	setupLogging(cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		return err
	}
	a.RunBackground(ctx)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           a.Router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		slog.Info("server starting", "port", cfg.Port, "env", cfg.Env, "embedded_worker", cfg.EmbeddedWorker)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// pprof profiling on a separate, local-only port (never expose it publicly).
	if cfg.PprofAddr != "" {
		go func() {
			slog.Info("pprof listening", "addr", cfg.PprofAddr)
			_ = http.ListenAndServe(cfg.PprofAddr, nil)
		}()
	}

	// Graceful shutdown: on Ctrl+C or SIGTERM, finish in-flight requests first.
	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		slog.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	a.Close(shutdownCtx)
	slog.Info("server stopped cleanly")
	return nil
}

// setupLogging uses readable text locally and JSON in production
// (log platforms parse JSON into searchable fields).
func setupLogging(cfg config.Config) {
	var h slog.Handler = slog.NewTextHandler(os.Stdout, nil)
	if cfg.IsProduction() {
		h = slog.NewJSONHandler(os.Stdout, nil)
		gin.SetMode(gin.ReleaseMode)
	}
	slog.SetDefault(slog.New(h))
}
