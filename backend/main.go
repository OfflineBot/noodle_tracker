// noodle_tracker keeps two markdown notes per module - the user's own and an
// agent's - about what they can do in a subject and what they cannot. It is an
// API and an MCP server, nothing else.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const version = "1.0.0"

func main() {
	if err := run(); err != nil {
		slog.Error("startup failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	addr := env("TRACKER_ADDR", "127.0.0.1:19081")
	dataDir := env("TRACKER_DATA_DIR", "./data")
	frontendDir := env("TRACKER_FRONTEND_DIR", "../frontend")
	token := os.Getenv("TRACKER_TOKEN")
	if token == "" {
		return errors.New("TRACKER_TOKEN must be set; it is what agents write with")
	}
	// The password opens the page and unlocks an agent's session. Without one of
	// its own it is the token, so nothing is ever open to everyone.
	password := env("TRACKER_PASSWORD", token)

	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	db, err := open(dataDir)
	if err != nil {
		return err
	}
	defer db.Close()

	server := &http.Server{
		Addr:              addr,
		Handler:           routes(db, token, password, frontendDir),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		slog.Info("shutting down")
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		server.Shutdown(shutdown)
	}()

	slog.Info("listening", "addr", addr, "version", version)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
