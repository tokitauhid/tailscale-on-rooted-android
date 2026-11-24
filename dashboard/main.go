package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tailscale-dash/internal/collector"
	"tailscale-dash/internal/config"
	"tailscale-dash/internal/server"
)

func main() {
	configPath := flag.String("config", "/data/adb/tailscale-dash/config.json", "path to JSON config file")
	listenAddr := flag.String("addr", "", "optional explicit host:port override (defaults to bind_interface IPv4)")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[tailscale-dash] ")

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *configPath, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	addr := *listenAddr
	if addr == "" {
		log.Printf("waiting for IPv4 on interface %s...", cfg.BindInterface)
		addr, err = server.WaitForInterfaceIPv4(ctx, cfg.BindInterface, cfg.Port, 2*time.Second)
		if err != nil {
			log.Fatalf("resolve bind address: %v", err)
		}
	}

	dev := collector.ReadDeviceInfo(ctx)
	state := server.NewState(cfg, dev, addr)

	// Perform initial telemetry & probe sweep synchronously before opening HTTP port.
	state.CollectFast(ctx)
	state.CollectProbes(ctx)

	go runPeriodic(ctx, 5*time.Second, func(c context.Context) {
		state.CollectFast(c)
	})
	probeInterval := time.Duration(cfg.ProbeIntervalSeconds) * time.Second
	if probeInterval < 5*time.Second {
		probeInterval = 30 * time.Second
	}
	go runPeriodic(ctx, probeInterval, func(c context.Context) {
		state.CollectProbes(c)
	})

	handler, err := server.NewHandler(state, WebFS)
	if err != nil {
		log.Fatalf("init handler: %v", err)
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("listening on http://%s (interface %s only, read-only)", addr, cfg.BindInterface)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		log.Printf("shutting down...")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		os.Exit(0)
	case srvErr := <-errCh:
		if srvErr != nil {
			log.Fatalf("server error: %v", srvErr)
		}
	}
}

func runPeriodic(ctx context.Context, every time.Duration, fn func(context.Context)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fn(ctx)
		}
	}
}
