// Command mma is the Go port of the MMA 1.0.0 media library workbench server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // embed timezone database so TZ works in a scratch container

	"mma/internal/config"
	"mma/internal/server"
)

func main() {
	health := flag.Bool("healthcheck", false, "probe the local /healthz endpoint and exit")
	configPath := flag.String("config", "", "path to mma.yaml (default: search ./mma.yaml, config/mma.yaml, <exe>/mma.yaml, /etc/mma/mma.yaml)")
	initConfig := flag.String("init-config", "", "write a commented example mma.yaml to this path and exit")
	flag.Parse()

	if *initConfig != "" {
		if err := config.InitSample(*initConfig); err != nil {
			log.Fatalf("[config] %v", err)
		}
		log.Printf("[config] 已生成示例配置: %s", *initConfig)
		return
	}

	cfg, err := server.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("[config] %v", err)
	}
	if *health {
		os.Exit(runHealthcheck(cfg))
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Printf("[mma] data dir: %v", err)
	}
	srv := server.New(cfg)
	stop := make(chan struct{})
	defer close(stop)
	go srv.StatsRefresher(stop)
	srv.StartCatalog()

	info := srv.ResolveFeatures()
	log.Printf("[mma] version=%s", cfg.Version)
	log.Printf("[mma] config=%s emby_db=%s (%s) progress=%s", cfg.ConfigFile, cfg.EmbyDB, okMissing(srv.EmbyDBOk()), cfg.ProgressFile)
	log.Printf("[features] mdc=%v source=%s reason=%s", info["mdc"], info["mdc_source"], info["mdc_reason"])

	httpSrv := &http.Server{
		Addr:              cfg.Host + ":" + strconv.Itoa(cfg.Port),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}
	// graceful shutdown on SIGINT/SIGTERM
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		httpSrv.Shutdown(ctx)
	}()
	log.Printf("listening on %s:%d", cfg.Host, cfg.Port)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	srv.Close()
}

// runHealthcheck probes the local /healthz endpoint (no auth required).
func runHealthcheck(cfg server.Config) int {
	host := cfg.Host
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	url := fmt.Sprintf("http://%s:%d/healthz", host, cfg.Port)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		fmt.Fprintln(os.Stderr, "healthcheck: status", resp.StatusCode)
		return 1
	}
	return 0
}

func okMissing(ok bool) string {
	if ok {
		return "ok"
	}
	return "missing"
}
