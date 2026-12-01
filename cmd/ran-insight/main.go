// Command ran-insight runs the RAN Insight services.
//
//	ran-insight all        everything in one process (in-memory by default; no Docker needed)
//	ran-insight simulate   publish simulated cell KPIs to Kafka
//	ran-insight ingest     consume KPIs from Kafka, store them and detect anomalies
//	ran-insight api        REST API, LLM assistant and dashboard
//
// Configuration comes from environment variables; see README.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/kherasam18/ran-insight/internal/api"
	"github.com/kherasam18/ran-insight/internal/assistant"
	"github.com/kherasam18/ran-insight/internal/bus"
	"github.com/kherasam18/ran-insight/internal/detect"
	"github.com/kherasam18/ran-insight/internal/ingest"
	"github.com/kherasam18/ran-insight/internal/insight"
	"github.com/kherasam18/ran-insight/internal/metrics"
	"github.com/kherasam18/ran-insight/internal/rag"
	"github.com/kherasam18/ran-insight/internal/sim"
	"github.com/kherasam18/ran-insight/internal/store"
)

var version = "dev"

type config struct {
	Brokers     []string
	Topic       string
	Group       string
	DatabaseURL string
	Cells       int
	Tick        time.Duration
	FaultRate   float64
	Seed        uint64
	HTTPAddr    string
	MetricsAddr string
	WebDir      string
	KBDir       string
	Retention   time.Duration
	LLMEnabled  bool
	LLMModel    string
	LLMEffort   string
	VoyageKey   string
	EmbedModel  string
}

func loadConfig() config {
	c := config{
		Topic:       env("KAFKA_TOPIC", "ran.kpi.samples"),
		Group:       env("KAFKA_GROUP", "ran-insight-ingest"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		Cells:       envInt("CELLS", 500),
		Tick:        envDuration("TICK", time.Second),
		FaultRate:   envFloat("FAULT_RATE", 0.0004),
		Seed:        uint64(envInt("SEED", 0)),
		HTTPAddr:    env("HTTP_ADDR", ":8080"),
		MetricsAddr: env("METRICS_ADDR", ":9091"),
		WebDir:      env("WEB_DIR", "web/dist"),
		KBDir:       env("KB_DIR", "docs/kb"),
		Retention:   envDuration("RETENTION", 6*time.Hour),
		LLMModel:    env("LLM_MODEL", "claude-opus-5-5"),
		LLMEffort:   env("LLM_EFFORT", "medium"),
		VoyageKey:   os.Getenv("VOYAGE_API_KEY"),
		EmbedModel:  env("EMBED_MODEL", "voyage-3.5"),
	}
	if b := os.Getenv("KAFKA_BROKERS"); b != "" {
		c.Brokers = strings.Split(b, ",")
	}
	if c.Seed == 0 {
		c.Seed = uint64(time.Now().UnixNano())
	}
	// The LLM is on when a credential is present. LLM_ENABLED=true also turns it on for
	// credentials the SDK finds elsewhere (e.g. an `ant auth login` profile); false forces it off.
	c.LLMEnabled = os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != ""
	if v := os.Getenv("LLM_ENABLED"); v != "" {
		c.LLMEnabled, _ = strconv.ParseBool(v)
	}
	return c
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]

	var handler slog.Handler = slog.NewJSONHandler(os.Stdout, nil)
	if cmd == "all" || os.Getenv("LOG_FORMAT") == "text" {
		handler = slog.NewTextHandler(os.Stdout, nil)
	}
	log := slog.New(handler).With("cmd", cmd)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := loadConfig()
	var err error
	switch cmd {
	case "all":
		err = runAll(ctx, cfg, log)
	case "simulate":
		err = runSimulate(ctx, cfg, log)
	case "ingest":
		err = runIngest(ctx, cfg, log)
	case "api":
		err = runAPI(ctx, cfg, log)
	case "version":
		fmt.Println(version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Error("exiting", "err", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: ran-insight <all|simulate|ingest|api|version>")
}

// runAll runs the simulator, ingest and API in one process. It uses the in-memory bus and store
// unless KAFKA_BROKERS or DATABASE_URL are set.
func runAll(ctx context.Context, cfg config, log *slog.Logger) error {
	st, storage, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()

	var pub bus.Publisher
	var con bus.Consumer
	if len(cfg.Brokers) > 0 {
		pub = bus.NewKafkaPublisher(cfg.Brokers, cfg.Topic)
		con = bus.NewKafkaConsumer(cfg.Brokers, cfg.Topic, cfg.Group, log)
		log.Info("using kafka", "brokers", cfg.Brokers, "topic", cfg.Topic)
	} else {
		mem := bus.NewMemory(64)
		pub, con = mem, mem
	}
	defer pub.Close()
	defer con.Close()

	simulator := sim.New(simConfig(cfg))
	pipeline := &ingest.Pipeline{Store: st, Detector: detect.New(detect.DefaultConfig()), Log: log}
	srv, err := buildAPI(ctx, cfg, st, storage, simulator, log)
	if err != nil {
		return err
	}
	log.Info("RAN Insight running", "cells", cfg.Cells, "storage", storage, "llm", cfg.LLMEnabled,
		"dashboard", "http://localhost"+cfg.HTTPAddr)

	return runGroup(ctx,
		func(ctx context.Context) error { return simulateLoop(ctx, simulator, pub, cfg.Tick, log) },
		func(ctx context.Context) error { return con.Consume(ctx, pipeline.Handle) },
		func(ctx context.Context) error {
			ingest.PruneLoop(ctx, st, cfg.Retention, 5*time.Minute, log)
			return nil
		},
		func(ctx context.Context) error { return serve(ctx, cfg.HTTPAddr, srv.Handler(), log) },
	)
}

func runSimulate(ctx context.Context, cfg config, log *slog.Logger) error {
	if len(cfg.Brokers) == 0 {
		return errors.New("KAFKA_BROKERS is required (use `ran-insight all` to run without Kafka)")
	}
	pub := bus.NewKafkaPublisher(cfg.Brokers, cfg.Topic)
	defer pub.Close()
	simulator := sim.New(simConfig(cfg))
	log.Info("simulating", "cells", cfg.Cells, "tick", cfg.Tick, "topic", cfg.Topic)
	return runGroup(ctx,
		func(ctx context.Context) error { return simulateLoop(ctx, simulator, pub, cfg.Tick, log) },
		func(ctx context.Context) error { return serve(ctx, cfg.MetricsAddr, opsHandler(), log) },
	)
}

func runIngest(ctx context.Context, cfg config, log *slog.Logger) error {
	if len(cfg.Brokers) == 0 {
		return errors.New("KAFKA_BROKERS is required (use `ran-insight all` to run without Kafka)")
	}
	st, storage, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	con := bus.NewKafkaConsumer(cfg.Brokers, cfg.Topic, cfg.Group, log)
	defer con.Close()
	pipeline := &ingest.Pipeline{Store: st, Detector: detect.New(detect.DefaultConfig()), Log: log}
	log.Info("ingesting", "topic", cfg.Topic, "group", cfg.Group, "storage", storage)
	return runGroup(ctx,
		func(ctx context.Context) error { return con.Consume(ctx, pipeline.Handle) },
		func(ctx context.Context) error {
			ingest.PruneLoop(ctx, st, cfg.Retention, 5*time.Minute, log)
			return nil
		},
		func(ctx context.Context) error { return serve(ctx, cfg.MetricsAddr, opsHandler(), log) },
	)
}

func runAPI(ctx context.Context, cfg config, log *slog.Logger) error {
	st, storage, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	srv, err := buildAPI(ctx, cfg, st, storage, nil, log)
	if err != nil {
		return err
	}
	return serve(ctx, cfg.HTTPAddr, srv.Handler(), log)
}

func simConfig(cfg config) sim.Config {
	sc := sim.DefaultConfig()
	sc.Cells, sc.FaultRate, sc.Seed = cfg.Cells, cfg.FaultRate, cfg.Seed
	return sc
}

func openStore(ctx context.Context, cfg config) (store.Store, string, error) {
	if cfg.DatabaseURL == "" {
		return store.NewMemory(900), "memory", nil
	}
	pg, err := store.NewPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, "", err
	}
	return pg, "postgres", nil
}

func buildAPI(ctx context.Context, cfg config, st store.Store, storage string, faults api.FaultInjector, log *slog.Logger) (*api.Server, error) {
	var emb rag.Embedder = rag.Hashing{}
	if cfg.VoyageKey != "" {
		emb = rag.NewVoyage(cfg.VoyageKey, cfg.EmbedModel)
	}
	index := &rag.Index{Store: st, Embedder: emb}
	n, err := index.BuildFromDir(ctx, cfg.KBDir)
	if err != nil && cfg.VoyageKey != "" {
		log.Warn("embedding with Voyage failed; falling back to the offline embedder", "err", err)
		emb = rag.Hashing{}
		index.Embedder = emb
		n, err = index.BuildFromDir(ctx, cfg.KBDir)
	}
	if err != nil {
		return nil, fmt.Errorf("index knowledge base: %w", err)
	}
	log.Info("knowledge base indexed", "chunks", n, "embedder", emb.Name())

	ins := &insight.Service{Store: st}
	asst := assistant.New(anthropic.NewClient(), assistant.Config{
		Enabled: cfg.LLMEnabled,
		Model:   cfg.LLMModel,
		Effort:  cfg.LLMEffort,
	}, ins, index, log)

	srv := &api.Server{
		Insight:   ins,
		Assistant: asst,
		Embedder:  emb.Name(),
		Storage:   storage,
		WebDir:    cfg.WebDir,
		Log:       log,
	}
	if faults != nil { // avoid a typed-nil interface when the simulator runs elsewhere
		srv.Faults = faults
	}
	return srv, nil
}

func simulateLoop(ctx context.Context, s *sim.Simulator, pub bus.Publisher, tick time.Duration, log *slog.Logger) error {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-t.C:
			batch := s.Tick(now)
			if err := pub.Publish(ctx, batch); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				log.Warn("publish failed; dropping this tick", "err", err)
				continue
			}
			metrics.SamplesPublished.Add(float64(len(batch)))
		}
	}
}

// opsHandler serves health and metrics for the services that have no API.
func opsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.Handle("GET /metrics", metrics.Handler())
	return mux
}

func serve(ctx context.Context, addr string, h http.Handler, log *slog.Logger) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", addr)
	select {
	case err := <-errc:
		return fmt.Errorf("http server on %s: %w", addr, err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

// runGroup runs every function until ctx ends or one of them fails, then cancels the rest.
func runGroup(ctx context.Context, fns ...func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var once sync.Once
	var first error
	for _, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(ctx); err != nil {
				once.Do(func() { first = err })
				cancel()
			}
		}()
	}
	wg.Wait()
	return first
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(key), 64); err == nil {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(key)); err == nil {
		return v
	}
	return def
}
