// Command mma is the Go port of the MMA 1.0.0 media library workbench server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // embed timezone database so TZ works in a scratch container

	"mma/internal/config"
	"mma/internal/server"
)

// rotateWriter appends log lines to a file and rotates it once it exceeds max
// bytes, keeping a single .1 backup. Used so stdout logs survive when the
// process is launched without a working journal.
type rotateWriter struct {
	mu   sync.Mutex
	path string
	max  int64
	f    *os.File
	size int64
}

func newRotateWriter(path string, max int64) *rotateWriter {
	w := &rotateWriter{path: path, max: max}
	w.open()
	return w
}

func (w *rotateWriter) open() {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	w.f = f
	if st, err := f.Stat(); err == nil {
		w.size = st.Size()
	}
}

func (w *rotateWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return len(p), nil
	}
	if w.size+int64(len(p)) > w.max {
		_ = w.f.Close()
		_ = os.Remove(w.path + ".1")
		_ = os.Rename(w.path, w.path+".1")
		w.f = nil
		w.size = 0
		w.open()
		if w.f == nil {
			return len(p), nil
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

// setupFileLog mirrors the standard logger to <dataDir>/mma.log (10MB rotate).
func setupFileLog(dataDir string) func() {
	if dataDir == "" {
		return func() {}
	}
	rw := newRotateWriter(filepath.Join(dataDir, "mma.log"), 10<<20)
	if rw.f == nil {
		log.Printf("[mma] log file disabled: cannot open %s/mma.log", dataDir)
		return func() {}
	}
	log.SetOutput(io.MultiWriter(os.Stderr, rw))
	return func() {
		rw.mu.Lock()
		defer rw.mu.Unlock()
		if rw.f != nil {
			_ = rw.f.Close()
			rw.f = nil
		}
	}
}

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
	closeLog := setupFileLog(cfg.DataDir)
	defer closeLog()
	srv := server.New(cfg)
	stop := make(chan struct{})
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
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	log.Printf("listening on %s:%d", cfg.Host, cfg.Port)
	select {
	case err := <-errCh:
		close(stop)
		srv.Close()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
		return
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(ctx); err != nil {
			log.Printf("[mma] shutdown: %v", err)
		}
		<-errCh
		close(stop)
		srv.Close()
		return
	}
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
