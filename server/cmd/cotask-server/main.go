// Command cotask-server runs the cotask HTTP API backed by SQLite.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gump/cotask/server/internal/apns"
	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/db"
	"github.com/gump/cotask/server/internal/httpapi"
	"github.com/gump/cotask/server/internal/push"
	"github.com/gump/cotask/server/internal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "migrate-0031" {
		if len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: cotask-server migrate-0031 DATABASE")
			os.Exit(2)
		}
		input := bufio.NewScanner(os.Stdin)
		err := db.MigrateChannelRoutes(os.Args[2], func(phase string) error {
			fmt.Println(phase)
			if !input.Scan() || input.Text() != "step" {
				return errors.New("migration paused before " + phase)
			}
			return nil
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("done")
		return
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load the configuration", "err", err)
		os.Exit(1)
	}
	// Production refuses to start without the key of the secrets.
	box, err := cfg.Secrets()
	if err != nil {
		slog.Error("secrets", "err", err)
		os.Exit(1)
	}
	if box == nil {
		slog.Warn("COTASK_SECRETS_KEY is not set: agent environments are stored as plain text")
	}

	if dir := filepath.Dir(cfg.DBPath); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			slog.Error("create data dir", "err", err)
			os.Exit(1)
		}
	}

	database, err := db.Open(cfg.DBPath)
	if err != nil {
		slog.Error("open database", "err", err)
		os.Exit(1)
	}
	defer database.Close()

	st := store.New(database)
	st.UseSecrets(box)
	// The values stored before the key are encrypted once the key is set.
	if n, err := st.SealAgentEnvs(context.Background()); err != nil {
		slog.Error("encrypt the agent environments", "err", err)
		os.Exit(1)
	} else if n > 0 {
		slog.Info("encrypted the agent environments", "agents", n)
	}
	if err := st.EnsureBuiltinSkills(context.Background()); err != nil {
		slog.Error("add the built-in skills", "err", err)
		os.Exit(1)
	}
	issuer := auth.NewIssuer(cfg.JWTSecret)
	api := httpapi.New(st, issuer, cfg)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Router(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// The engine reacts to requests. The sweep covers what no request
	// triggers: timeouts and wait steps.
	sweepCtx, stopSweep := context.WithCancel(context.Background())
	defer stopSweep()
	go api.RunSweeper(sweepCtx, 30*time.Second)
	// The scheduler starts the runs of the schedules of the projects.
	go api.RunScheduler(sweepCtx, 30*time.Second)
	// Pushes of the inbox to the iOS app.
	if cfg.PushEnabled() {
		key, err := apns.ParseKey(cfg.APNsKey)
		if err != nil {
			slog.Error("COTASK_APNS_KEY", "err", err)
			os.Exit(1)
		}
		client := &apns.Client{KeyID: cfg.APNsKeyID, TeamID: cfg.APNsTeamID, Topic: cfg.APNsTopic, Key: key}
		w := &push.Worker{Store: st, Sender: client, Interval: 30 * time.Second}
		go w.Run(sweepCtx)
		slog.Info("push notifications on", "topic", cfg.APNsTopic)
	} else if n, err := st.ClearPushes(context.Background()); err == nil && n > 0 {
		// Nothing sends them: a queue from a time with a key is dropped.
		slog.Info("push notifications off: dropped the queue", "pushes", n)
	}

	streams, endStreams := context.WithCancel(context.Background())
	defer endStreams()
	srv.BaseContext = func(net.Listener) context.Context { return streams }

	go func() {
		slog.Info("cotask server listening", "addr", cfg.Addr, "db", cfg.DBPath, "files", api.StorageName())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	slog.Info("shutting down")
	// Event streams stay open for hours. They end with the base context;
	// without this, the shutdown waits for them until its time limit.
	endStreams()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("graceful shutdown failed", "err", err)
	}
}
