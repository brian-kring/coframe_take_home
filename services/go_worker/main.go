package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/twmb/franz-go/pkg/kgo"
	_ "github.com/marcboeker/go-duckdb"
)

type Event struct {
	SiteID    string  `json:"site_id"`
	PageURL   string  `json:"page_url"`
	LCPMs     float64 `json:"lcp_ms"`
	Timestamp string  `json:"timestamp"`
	SessionID string  `json:"session_id"`
}

var (
	eventsConsumed = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "worker_events_consumed_total",
		Help: "Total number of events consumed from the queue.",
	})
	eventsErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "worker_events_errors_total",
		Help: "Total number of event processing errors.",
	})
	aggregationDuration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "worker_aggregation_duration_seconds",
		Help:    "Time spent computing aggregates per event.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1},
	})
)

func init() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	prometheus.MustRegister(eventsConsumed)
	prometheus.MustRegister(eventsErrors)
	prometheus.MustRegister(aggregationDuration)
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	brokers := env("REDPANDA_BROKERS", "redpanda:9093")
	topic := env("REDPANDA_TOPIC", "events")
	consumerGroup := env("REDPANDA_CONSUMER_GROUP", "go-worker")
	dbPath := env("DB_PATH", "/data/aggregates.db")
	metricsPort := env("METRICS_PORT", "2112")
	healthPort := env("HEALTH_PORT", "8080")

	log.Printf("Starting Go worker: brokers=%s topic=%s group=%s db=%s", brokers, topic, consumerGroup, dbPath)

	db, err := initDB(dbPath)
	if err != nil {
		log.Fatalf("Failed to init database: %v", err)
	}
	defer db.Close()

	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers),
		kgo.ConsumerGroup(consumerGroup),
		kgo.ConsumeTopics(topic),
		kgo.AllowAutoTopicCreation(),
		kgo.WithLogger(kgo.BasicLogger(os.Stderr, kgo.LogLevelWarn, nil)),
	)
	if err != nil {
		log.Fatalf("Failed to create Kafka client: %v", err)
	}
	defer client.Close()

	healthMux := http.NewServeMux()
	healthMux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.Ping(); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte("db unavailable"))
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	healthServer := &http.Server{
		Addr:    ":" + healthPort,
		Handler: healthMux,
	}

	metricsMux := http.NewServeMux()
	metricsMux.Handle("/metrics", promhttp.Handler())

	metricsServer := &http.Server{
		Addr:    ":" + metricsPort,
		Handler: metricsMux,
	}

	go func() {
		log.Printf("Health endpoint listening on :%s", healthPort)
		if err := healthServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("Health server error: %v", err)
		}
	}()

	go func() {
		log.Printf("Metrics endpoint listening on :%s", metricsPort)
		if err := metricsServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("Metrics server error: %v", err)
		}
	}()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		consumeLoop(ctx, client, db)
	}()

	<-ctx.Done()
	log.Println("Shutting down...")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	wg.Wait()

	healthServer.Shutdown(shutdownCtx)
	metricsServer.Shutdown(shutdownCtx)

	log.Println("Worker stopped.")
}

func initDB(path string) (*sql.DB, error) {
	db, err := sql.Open("duckdb", path)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	schema := `
	CREATE TABLE IF NOT EXISTS events (
		site_id TEXT NOT NULL,
		page_url TEXT NOT NULL,
		lcp_ms DOUBLE NOT NULL,
		timestamp TEXT NOT NULL,
		session_id TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_events_pair ON events(site_id, page_url);

	CREATE TABLE IF NOT EXISTS aggregates (
		site_id TEXT NOT NULL,
		page_url TEXT NOT NULL,
		event_count BIGINT NOT NULL DEFAULT 0,
		p75_lcp_ms DOUBLE,
		last_seen TEXT,
		PRIMARY KEY (site_id, page_url)
	);
	`
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}

	return db, nil
}

func consumeLoop(ctx context.Context, client *kgo.Client, db *sql.DB) {
	for {
		select {
		case <-ctx.Done():
			log.Println("Draining in-flight work...")
			drain(client, db)
			return
		default:
		}

		fetches := client.PollFetches(ctx)
		if fetches.IsClientClosed() {
			return
		}

		if errs := fetches.Errors(); len(errs) > 0 {
			for _, fErr := range errs {
				log.Printf("Fetch error: topic=%s partition=%d: %v", fErr.Topic, fErr.Partition, fErr.Err)
				eventsErrors.Add(1)
			}
			continue
		}

		iter := fetches.RecordIter()
		for !iter.Done() {
			record := iter.Next()
			if err := processRecord(db, record); err != nil {
				log.Printf("Error processing record: %v", err)
				eventsErrors.Add(1)
			} else {
				eventsConsumed.Add(1)
			}
		}
	}
}

func drain(client *kgo.Client, db *sql.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	for {
		fetches := client.PollFetches(ctx)
		if fetches.IsClientClosed() {
			return
		}
		iter := fetches.RecordIter()
		hasRecords := false
		for !iter.Done() {
			hasRecords = true
			record := iter.Next()
			if err := processRecord(db, record); err != nil {
				log.Printf("Drain error: %v", err)
				eventsErrors.Add(1)
			} else {
				eventsConsumed.Add(1)
			}
		}
		if !hasRecords {
			return
		}
	}
}

func processRecord(db *sql.DB, record *kgo.Record) error {
	var event Event
	if err := json.Unmarshal(record.Value, &event); err != nil {
		return fmt.Errorf("unmarshal: %w", err)
	}

	if event.SiteID == "" || event.PageURL == "" {
		return fmt.Errorf("missing required fields: site_id=%q page_url=%q", event.SiteID, event.PageURL)
	}

	start := time.Now()
	defer func() {
		aggregationDuration.Observe(time.Since(start).Seconds())
	}()

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	_, err = tx.Exec(
		"INSERT INTO events (site_id, page_url, lcp_ms, timestamp, session_id) VALUES (?, ?, ?, ?, ?)",
		event.SiteID, event.PageURL, event.LCPMs, event.Timestamp, event.SessionID,
	)
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}

	rows, err := tx.Query(
		"SELECT lcp_ms FROM events WHERE site_id = ? AND page_url = ? ORDER BY lcp_ms",
		event.SiteID, event.PageURL,
	)
	if err != nil {
		return fmt.Errorf("query lcp values: %w", err)
	}

	var values []float64
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return fmt.Errorf("scan: %w", err)
		}
		values = append(values, v)
	}
	rows.Close()

	p75 := percentile(values, 0.75)

	_, err = tx.Exec(
		`INSERT INTO aggregates (site_id, page_url, event_count, p75_lcp_ms, last_seen)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (site_id, page_url) DO UPDATE SET
		   event_count = EXCLUDED.event_count,
		   p75_lcp_ms = EXCLUDED.p75_lcp_ms,
		   last_seen = EXCLUDED.last_seen`,
		event.SiteID, event.PageURL, len(values), p75, event.Timestamp,
	)
	if err != nil {
		return fmt.Errorf("upsert aggregate: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	idx := p * float64(len(values)-1)
	lower := int(math.Floor(idx))
	upper := int(math.Ceil(idx))
	if lower == upper {
		return values[lower]
	}
	frac := idx - float64(lower)
	return values[lower] + frac*(values[upper]-values[lower])
}
