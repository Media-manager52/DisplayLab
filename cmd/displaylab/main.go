// SPDX-License-Identifier: AGPL-3.0-only

// Command displaylab runs the DisplayLab measurement server and web UI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/Media-manager52/DisplayLab/internal/api"
	"github.com/Media-manager52/DisplayLab/internal/auth"
	"github.com/Media-manager52/DisplayLab/internal/events"
	"github.com/Media-manager52/DisplayLab/internal/lockfile"
	"github.com/Media-manager52/DisplayLab/internal/measurement"
	"github.com/Media-manager52/DisplayLab/internal/storage"
	"github.com/Media-manager52/DisplayLab/internal/webui"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "0.1.0-dev"

// DefaultPort is the loopback port of the desktop UI.
const DefaultPort = 8710

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "displaylab:", err)
		os.Exit(1)
	}
}

func defaultDataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "DisplayLab"
	}
	return filepath.Join(dir, "DisplayLab")
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("displaylab", flag.ContinueOnError)
	dataDir := fs.String("data-dir", defaultDataDir(), "directory for the database and local CA")
	port := fs.Int("port", DefaultPort, "loopback port for the desktop UI")
	logLevel := fs.String("log-level", "info", "log level: debug, info, warn or error")
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println("DisplayLab", version)
		return nil
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(*logLevel)); err != nil {
		return fmt.Errorf("invalid -log-level: %w", err)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	if *port < 1 || *port > 65535 {
		return fmt.Errorf("invalid -port %d", *port)
	}

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	lock, err := lockfile.Acquire(*dataDir)
	if err != nil {
		return err
	}
	defer lock.Release()

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := storage.Open(ctx, filepath.Join(*dataDir, "displaylab.db"))
	if err != nil {
		return err
	}
	defer store.Close()

	bus := events.NewBus(0)
	sims := measurement.NewSimulatorProvider()
	engine := measurement.New(store, bus, sims, log, version)
	if err := engine.Recover(ctx); err != nil {
		return err
	}
	authm := auth.NewManager(store)

	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return fmt.Errorf("cannot listen on port %d: %w", *port, err)
	}
	server := api.New(api.Config{Version: version, DataDir: *dataDir, Loopback: ln.Addr().(*net.TCPAddr)},
		api.Deps{Store: store, Engine: engine, Sims: sims, Bus: bus, Auth: authm, Web: webui.FS(), Log: log})
	httpSrv := server.NewLoopbackServer()
	serveErr := make(chan error, 1)
	go func() { serveErr <- httpSrv.Serve(ln) }()

	url := fmt.Sprintf("http://127.0.0.1:%d/#login=%s", *port, authm.AdminToken())
	fmt.Fprintf(os.Stderr, "\nDisplayLab %s\n\n  Open the desktop UI on this computer:\n  %s\n\n"+
		"  The link signs you in; keep it private. It changes every time DisplayLab starts.\n"+
		"  Version 0.1 measures with the built-in simulator only. All results are marked SIMULATED.\n\n", version, url)
	log.Info("DisplayLab started", "version", version, "dataDir", *dataDir, "port", *port)

	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := engine.Shutdown(shutdownCtx); err != nil {
		log.Error("engine shutdown", "err", err)
	}
	server.Shutdown(shutdownCtx)
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Error("http shutdown", "err", err)
	}
	return nil
}
