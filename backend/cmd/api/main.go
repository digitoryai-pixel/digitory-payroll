// Command api runs the Digitory Payroll HTTP service.
//
//	DATABASE_URL=postgres://payroll:payroll@localhost:5432/payroll?sslmode=disable \
//	PLATFORM_KEY=change-me go run ./cmd/api
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/api"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/db"
	"github.com/digitoryai-pixel/digitory-payroll/backend/internal/face"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	d, err := db.Open(env("DATABASE_URL", "postgres://payroll:payroll@localhost:5432/payroll?sslmode=disable"))
	if err != nil {
		log.Error("db open", "err", err)
		os.Exit(1)
	}
	if err := d.Migrate(context.Background()); err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	srv := &http.Server{
		Addr: ":" + env("PORT", "8080"),
		Handler: (&api.Server{DB: d, PlatformKey: os.Getenv("PLATFORM_KEY"), CORSOrigin: os.Getenv("CORS_ORIGIN"), Log: log,
			Face: face.NewClient(os.Getenv("FACE_SERVICE_URL"), os.Getenv("FACE_SERVICE_KEY"))}).Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("serve", "err", err)
			os.Exit(1)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
}
