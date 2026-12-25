// Command worker runs background jobs (emails) and the due-date reminder
// scheduler without the HTTP server. Use it when you run the API with
// EMBEDDED_WORKER=false and want to scale workers separately.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/wiz-jayyy/TeamBoard-be/internal/app"
	"github.com/wiz-jayyy/TeamBoard-be/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "error", err)
		os.Exit(1)
	}
	if cfg.IsProduction() {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	}
	cfg.MigrateOnStart = false // the API owns migrations

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, cfg, app.Options{})
	if err != nil {
		slog.Error("start worker", "error", err)
		os.Exit(1)
	}
	slog.Info("worker starting")
	_ = a.RunWorker(ctx)

	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a.Close(closeCtx)
	slog.Info("worker stopped")
}
