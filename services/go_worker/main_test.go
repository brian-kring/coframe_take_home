package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

func TestPercentile(t *testing.T) {
	tests := []struct {
		name   string
		values []float64
		p      float64
		want   float64
	}{
		{"empty", []float64{}, 0.75, 0},
		{"single", []float64{100}, 0.75, 100},
		{"two values p75", []float64{100, 200}, 0.75, 175},
		{"four values p75", []float64{100, 200, 300, 400}, 0.75, 325},
		{"five values p75", []float64{100, 200, 300, 400, 500}, 0.75, 400},
		{"three values p75", []float64{100, 200, 300}, 0.75, 250},
		{"p50 median odd", []float64{100, 200, 300}, 0.50, 200},
		{"p50 median even", []float64{100, 200, 300, 400}, 0.50, 250},
		{"p100 max", []float64{100, 200, 300}, 1.0, 300},
		{"p0 min", []float64{100, 200, 300}, 0.0, 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := percentile(tt.values, tt.p)
			if got != tt.want {
				t.Errorf("percentile(%v, %v) = %v, want %v", tt.values, tt.p, got, tt.want)
			}
		})
	}
}

func TestProcessRecord(t *testing.T) {
	db, err := initDB("")
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	siteID := "site-test"
	pageURL := "https://example.com/test"

	records := []struct {
		lcpMs     float64
		sessionID string
		timestamp string
	}{
		{100.0, "sess-1", "2025-01-01T00:00:01Z"},
		{200.0, "sess-2", "2025-01-01T00:00:02Z"},
		{300.0, "sess-3", "2025-01-01T00:00:03Z"},
	}

	for i, r := range records {
		event := Event{
			SiteID:    siteID,
			PageURL:   pageURL,
			LCPMs:     r.lcpMs,
			Timestamp: r.timestamp,
			SessionID: r.sessionID,
		}
		data, err := json.Marshal(event)
		if err != nil {
			t.Fatalf("marshal event %d: %v", i, err)
		}

		kafkaRecord := &kgo.Record{Value: data}
		if err := processRecord(db, kafkaRecord); err != nil {
			t.Fatalf("processRecord %d: %v", i, err)
		}
	}

	var eventCount int64
	var p75LCP float64
	var lastSeen string
	err = db.QueryRow(
		"SELECT event_count, p75_lcp_ms, last_seen FROM aggregates WHERE site_id = ? AND page_url = ?",
		siteID, pageURL,
	).Scan(&eventCount, &p75LCP, &lastSeen)
	if err != nil {
		t.Fatalf("query aggregate: %v", err)
	}

	if eventCount != 3 {
		t.Errorf("event_count = %d, want 3", eventCount)
	}
	if p75LCP != 250.0 {
		t.Errorf("p75_lcp_ms = %v, want 250", p75LCP)
	}
	if lastSeen != "2025-01-01T00:00:03Z" {
		t.Errorf("last_seen = %s, want 2025-01-01T00:00:03Z", lastSeen)
	}
}

func TestProcessRecord_MultiplePages(t *testing.T) {
	db, err := initDB("")
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	type page struct {
		siteID  string
		pageURL string
		lcpVals []float64
	}

	pages := []page{
		{"site-a", "https://a.com/page1", []float64{100, 200, 300}},
		{"site-a", "https://a.com/page2", []float64{50, 150}},
		{"site-b", "https://b.com/home", []float64{400}},
	}

	for _, pg := range pages {
		for i, lcp := range pg.lcpVals {
			event := Event{
				SiteID:    pg.siteID,
				PageURL:   pg.pageURL,
				LCPMs:     lcp,
				Timestamp: fmt.Sprintf("2025-01-01T00:00:%02dZ", i),
				SessionID: fmt.Sprintf("sess-%s-%d", pg.pageURL, i),
			}
			data, _ := json.Marshal(event)
			if err := processRecord(db, &kgo.Record{Value: data}); err != nil {
				t.Fatalf("processRecord: %v", err)
			}
		}
	}

	type want struct {
		siteID  string
		pageURL string
		count   int64
		p75     float64
	}

	wants := []want{
		{"site-a", "https://a.com/page1", 3, 250.0},
		{"site-a", "https://a.com/page2", 2, 125.0},
		{"site-b", "https://b.com/home", 1, 400.0},
	}

	for _, w := range wants {
		var count int64
		var p75 float64
		err := db.QueryRow(
			"SELECT event_count, p75_lcp_ms FROM aggregates WHERE site_id = ? AND page_url = ?",
			w.siteID, w.pageURL,
		).Scan(&count, &p75)
		if err != nil {
			t.Errorf("query (%s, %s): %v", w.siteID, w.pageURL, err)
			continue
		}
		if count != w.count {
			t.Errorf("(%s, %s) event_count = %d, want %d", w.siteID, w.pageURL, count, w.count)
		}
		if p75 != w.p75 {
			t.Errorf("(%s, %s) p75_lcp_ms = %v, want %v", w.siteID, w.pageURL, p75, w.p75)
		}
	}
}

func TestProcessRecord_RejectsBadInput(t *testing.T) {
	db, err := initDB("")
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	badRec := &kgo.Record{Value: []byte("not-json")}
	if err := processRecord(db, badRec); err == nil {
		t.Error("expected error for invalid JSON")
	}

	missingFields := Event{SiteID: "", PageURL: ""}
	data, _ := json.Marshal(missingFields)
	badRec = &kgo.Record{Value: data}
	if err := processRecord(db, badRec); err == nil {
		t.Error("expected error for missing required fields")
	}
}

func TestIntegration_Pipeline(t *testing.T) {
	brokers := os.Getenv("REDPANDA_BROKERS")
	if brokers == "" {
		brokers = "redpanda:9093"
	}

	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers),
		kgo.RequestTimeoutOverhead(5*time.Second),
	)
	if err != nil {
		t.Fatalf("create client: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := client.Ping(ctx); err != nil {
		t.Skipf("Redpanda not reachable at %s: %v", brokers, err)
	}
	client.Close()

	topic := fmt.Sprintf("test-events-%d", time.Now().UnixNano())
	group := fmt.Sprintf("test-worker-%d", time.Now().UnixNano())

	testPipeline(t, brokers, topic, group)
}

func testPipeline(t *testing.T, brokers, topic, group string) {
	t.Helper()

	func() {
		adminClient, err := kgo.NewClient(
			kgo.SeedBrokers(brokers),
			kgo.RequestTimeoutOverhead(10*time.Second),
		)
		if err != nil {
			t.Fatalf("create admin client: %v", err)
		}
		defer adminClient.Close()

		adminCtx, adminCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer adminCancel()

		adm := kadm.NewClient(adminClient)
		_, err = adm.CreateTopics(adminCtx, 1, 1, nil, topic)
		if err != nil {
			t.Fatalf("create topic %s: %v", topic, err)
		}
		t.Logf("Created topic %s", topic)
	}()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")

	db, err := initDB(dbPath)
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	consumer, err := kgo.NewClient(
		kgo.SeedBrokers(brokers),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	if err != nil {
		t.Fatalf("create consumer: %v", err)
	}
	defer consumer.Close()

	fixedSite := "test-site-001"
	fixedPage := "https://example.com/page1"

	produced := produceTestEvents(t, brokers, topic, fixedSite, fixedPage)
	t.Logf("Produced %d events to topic %s", produced, topic)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	consumed := 0
	for consumed < produced {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout: consumed %d of %d events", consumed, produced)
		default:
		}

		fetches := consumer.PollFetches(ctx)
		if fetches.IsClientClosed() {
			break
		}

		if errs := fetches.Errors(); len(errs) > 0 {
			for _, fErr := range errs {
				t.Logf("fetch error: %v", fErr.Err)
			}
			continue
		}

		iter := fetches.RecordIter()
		for !iter.Done() {
			record := iter.Next()
			if err := processRecord(db, record); err != nil {
				t.Errorf("processRecord: %v", err)
				continue
			}
			consumed++
		}
	}

	t.Logf("Consumed %d events", consumed)

	var eventCount int64
	var p75LCP float64
	var lastSeen string
	err = db.QueryRow(
		"SELECT event_count, p75_lcp_ms, last_seen FROM aggregates WHERE site_id = ? AND page_url = ?",
		fixedSite, fixedPage,
	).Scan(&eventCount, &p75LCP, &lastSeen)
	if err != nil {
		t.Fatalf("query aggregate: %v", err)
	}

	if eventCount != int64(produced) {
		t.Errorf("event_count = %d, want %d", eventCount, produced)
	}

	expectedP75 := percentile([]float64{100, 200, 300, 400, 500}, 0.75)
	if p75LCP != expectedP75 {
		t.Errorf("p75_lcp_ms = %v, want %v", p75LCP, expectedP75)
	}

	if lastSeen != "2025-01-01T00:00:05Z" {
		t.Errorf("last_seen = %s, want 2025-01-01T00:00:05Z", lastSeen)
	}

	rows, err := db.Query("SELECT site_id, page_url, event_count FROM aggregates ORDER BY site_id, page_url")
	if err != nil {
		t.Fatalf("query all aggregates: %v", err)
	}
	defer rows.Close()

	t.Log("Aggregates after pipeline:")
	for rows.Next() {
		var sid, purl string
		var cnt int64
		if err := rows.Scan(&sid, &purl, &cnt); err != nil {
			t.Errorf("scan: %v", err)
			continue
		}
		t.Logf("  site_id=%s page_url=%s event_count=%d", sid, purl, cnt)
	}
}

func produceTestEvents(t *testing.T, brokers, topic, siteID, pageURL string) int {
	t.Helper()

	producer, err := kgo.NewClient(
		kgo.SeedBrokers(brokers),
		kgo.DefaultProduceTopic(topic),
	)
	if err != nil {
		t.Fatalf("create producer: %v", err)
	}
	defer producer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := producer.Ping(ctx); err != nil {
		t.Fatalf("producer ping: %v", err)
	}

	lcpValues := []float64{100, 200, 300, 400, 500}
	for i, lcp := range lcpValues {
		event := Event{
			SiteID:    siteID,
			PageURL:   pageURL,
			LCPMs:     lcp,
			Timestamp: fmt.Sprintf("2025-01-01T00:00:%02dZ", i+1),
			SessionID: fmt.Sprintf("test-session-%d", i),
		}
		data, err := json.Marshal(event)
		if err != nil {
			t.Fatalf("marshal event %d: %v", i, err)
		}

		rec := &kgo.Record{Value: data}
		res := producer.ProduceSync(ctx, rec)
		if err := res.FirstErr(); err != nil {
			t.Fatalf("produce event %d: %v", i, err)
		}
	}

	return len(lcpValues)
}
