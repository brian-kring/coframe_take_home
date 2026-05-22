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
	"strings"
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
	healthMux.HandleFunc("/aggregates", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		siteID := r.URL.Query().Get("site_id")
		aggregates, err := queryAggregates(db, siteID)
		if err != nil {
			log.Printf("Error querying aggregates: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"aggregates": aggregates}); err != nil {
			log.Printf("Error encoding aggregates: %v", err)
		}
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
	var db *sql.DB
	var err error

	for attempt := 0; attempt < 10; attempt++ {
		db, err = sql.Open("duckdb", path)
		if err != nil {
			return nil, fmt.Errorf("open: %w", err)
		}

		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)

		if err = db.Ping(); err == nil {
			break
		}

		db.Close()

		if !strings.Contains(err.Error(), "Conflicting lock") {
			return nil, fmt.Errorf("ping: %w", err)
		}

		if attempt < 9 {
			delay := time.Duration(1<<attempt) * time.Second
			log.Printf("DuckDB lock conflict (attempt %d/10), retrying in %v...", attempt+1, delay)
			time.Sleep(delay)
		}
	}

	if err != nil {
		return nil, fmt.Errorf("duckdb unavailable after 10 attempts: %w", err)
	}

	schema := `
	CREATE TABLE IF NOT EXISTS events (
		site_id TEXT NOT NULL,
		page_url TEXT NOT NULL,
		lcp_ms DOUBLE NOT NULL,
		timestamp TIMESTAMP NOT NULL,
		session_id TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_events_pair ON events(site_id, page_url, timestamp);

	CREATE TABLE IF NOT EXISTS aggregates (
		site_id TEXT NOT NULL,
		page_url TEXT NOT NULL,
		event_count BIGINT NOT NULL DEFAULT 0,
		p75_lcp_ms DOUBLE,
		last_seen TIMESTAMP,
		window_start TIMESTAMP,
		PRIMARY KEY (site_id, page_url)
	);
	`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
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

const windowDuration = 5 * time.Minute

func processRecord(db *sql.DB, record *kgo.Record) error {
	var event Event
	if err := json.Unmarshal(record.Value, &event); err != nil {
		return fmt.Errorf("unmarshal: %w", err)
	}

	if event.SiteID == "" || event.PageURL == "" {
		return fmt.Errorf("missing required fields: site_id=%q page_url=%q", event.SiteID, event.PageURL)
	}

	eventTime, err := time.Parse(time.RFC3339, event.Timestamp)
	if err != nil {
		return fmt.Errorf("parse timestamp %q: %w", event.Timestamp, err)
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
		event.SiteID, event.PageURL, event.LCPMs, eventTime, event.SessionID,
	)
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}

	windowStart := eventTime.Add(-windowDuration)

	rows, err := tx.Query(
		"SELECT lcp_ms FROM events WHERE site_id = ? AND page_url = ? AND timestamp >= ? ORDER BY lcp_ms",
		event.SiteID, event.PageURL, windowStart,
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
		`INSERT INTO aggregates (site_id, page_url, event_count, p75_lcp_ms, last_seen, window_start)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (site_id, page_url) DO UPDATE SET
		   event_count = EXCLUDED.event_count,
		   p75_lcp_ms = EXCLUDED.p75_lcp_ms,
		   last_seen = EXCLUDED.last_seen,
		   window_start = EXCLUDED.window_start`,
		event.SiteID, event.PageURL, len(values), p75, eventTime, windowStart,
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

type aggregateRow struct {
	SiteID      string  `json:"site_id"`
	PageURL     string  `json:"page_url"`
	EventCount  int64   `json:"event_count"`
	P75LCPMs    float64 `json:"p75_lcp_ms"`
	LastSeen    string  `json:"last_seen"`
	WindowStart string  `json:"window_start"`
}

func queryAggregates(db *sql.DB, siteID string) ([]aggregateRow, error) {
	now := time.Now()
	windowStart := now.Add(-windowDuration)

	rows, err := db.Query(
		`SELECT site_id, page_url, count(*) as event_count,
		        quantile(lcp_ms, 0.75) as p75,
		        max(timestamp) as last_seen
		 FROM events
		 WHERE timestamp >= ?
		 GROUP BY site_id, page_url
		 ORDER BY event_count DESC`,
		windowStart,
	)
	if err != nil {
		return nil, fmt.Errorf("query aggregates: %w", err)
	}
	defer rows.Close()

	var results []aggregateRow
	for rows.Next() {
		var r aggregateRow
		var p75 sql.NullFloat64
		var lastSeen sql.NullTime
		if err := rows.Scan(&r.SiteID, &r.PageURL, &r.EventCount, &p75, &lastSeen); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		if p75.Valid {
			r.P75LCPMs = p75.Float64
		}
		if lastSeen.Valid {
			r.LastSeen = lastSeen.Time.Format(time.RFC3339)
		}
		r.WindowStart = windowStart.Format(time.RFC3339)
		if siteID != "" && r.SiteID != siteID {
			continue
		}
		results = append(results, r)
	}
	if results == nil {
		results = []aggregateRow{}
	}
	return results, rows.Err()
}
