// Command patrol-scheduler runs the forest patrol scheduling HTTP service.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/httpapi"
	"github.com/forest/patrol-scheduler/internal/scheduler"
	"github.com/forest/patrol-scheduler/internal/store"
	"github.com/forest/patrol-scheduler/internal/timeutil"
)

// Config is the service configuration loaded from disk.
type Config struct {
	StationID               string  `json:"station_id"`
	StationName             string  `json:"station_name"`
	Latitude                float64 `json:"latitude"`
	Longitude               float64 `json:"longitude"`
	TimezoneOffsetHours     int     `json:"timezone_offset_hours"`
	ListenAddr              string  `json:"listen_addr"`
	RecoveryIntervalSeconds int     `json:"recovery_interval_seconds"`
	UploadBackoffMS         int     `json:"upload_backoff_ms"`
}

func loadConfig(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, err
	}
	if c.ListenAddr == "" {
		c.ListenAddr = ":52640"
	}
	if c.RecoveryIntervalSeconds == 0 {
		c.RecoveryIntervalSeconds = 30
	}
	if c.UploadBackoffMS == 0 {
		c.UploadBackoffMS = 500
	}
	return c, nil
}

func main() {
	cfgPath := flag.String("config", "config.json", "path to configuration file")
	flag.Parse()

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *cfgPath, err)
	}

	zone := time.FixedZone("STATION", cfg.TimezoneOffsetHours*3600)
	cat := domain.SampleCatalog(cfg.StationID)
	st := store.NewStore(cat)
	cache := store.NewUploadCache()
	loc := timeutil.Location{Latitude: cfg.Latitude, Longitude: cfg.Longitude}
	svc := scheduler.NewService(st, cache, loc,
		scheduler.WithZone(zone),
		scheduler.WithBackoff(time.Duration(cfg.UploadBackoffMS)*time.Millisecond),
	)
	recovery := scheduler.NewRecovery(svc, st, cache)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go recovery.Run(ctx, time.Duration(cfg.RecoveryIntervalSeconds)*time.Second)

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           httpapi.NewRouter(svc, st, cache, recovery),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Printf("patrol scheduler listening on %s (station %s %s)",
			cfg.ListenAddr, cfg.StationID, cfg.StationName)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println("shutdown signal received, draining...")

	shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutCancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	cancel()
}
