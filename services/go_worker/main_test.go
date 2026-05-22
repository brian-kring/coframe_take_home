package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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
	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)

	records := []struct {
		lcpMs     float64
		sessionID string
		timestamp time.Time
	}{
		{100.0, "sess-1", baseTime},
		{200.0, "sess-2", baseTime.Add(30 * time.Second)},
		{300.0, "sess-3", baseTime.Add(60 * time.Second)},
	}

	for i, r := range records {
		event := Event{
			SiteID:    siteID,
			PageURL:   pageURL,
			LCPMs:     r.lcpMs,
			Timestamp:  r.timestamp.Format(time.RFC3339),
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
	err = db.QueryRow(
		"SELECT event_count, p75_lcp_ms FROM aggregates WHERE site_id = ? AND page_url = ?",
		siteID, pageURL,
	).Scan(&eventCount, &p75LCP)
	if err != nil {
		t.Fatalf("query aggregate: %v", err)
	}

	if eventCount != 3 {
		t.Errorf("event_count = %d, want 3", eventCount)
	}
	if p75LCP != 250.0 {
		t.Errorf("p75_lcp_ms = %v, want 250", p75LCP)
	}
}

func TestProcessRecord_MultiplePages(t *testing.T) {
	db, err := initDB("")
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)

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
				Timestamp:  baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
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

func TestProcessRecord_WindowExcludesOldEvents(t *testing.T) {
	db, err := initDB("")
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	siteID := "site-window"
	pageURL := "https://example.com/window-test"
	recentTime := time.Date(2025, 3, 1, 12, 5, 0, 0, time.UTC)

	oldEvent := Event{
		SiteID:    siteID,
		PageURL:   pageURL,
		LCPMs:     500.0,
		Timestamp:  recentTime.Add(-6 * time.Minute).Format(time.RFC3339),
		SessionID: "old-session",
	}
	data, _ := json.Marshal(oldEvent)
	if err := processRecord(db, &kgo.Record{Value: data}); err != nil {
		t.Fatalf("processRecord old event: %v", err)
	}

	recentEvent := Event{
		SiteID:    siteID,
		PageURL:   pageURL,
		LCPMs:     200.0,
		Timestamp:  recentTime.Format(time.RFC3339),
		SessionID: "recent-session",
	}
	data, _ = json.Marshal(recentEvent)
	if err := processRecord(db, &kgo.Record{Value: data}); err != nil {
		t.Fatalf("processRecord recent event: %v", err)
	}

	var eventCount int64
	var p75LCP float64
	err = db.QueryRow(
		"SELECT event_count, p75_lcp_ms FROM aggregates WHERE site_id = ? AND page_url = ?",
		siteID, pageURL,
	).Scan(&eventCount, &p75LCP)
	if err != nil {
		t.Fatalf("query aggregate: %v", err)
	}

	if eventCount != 1 {
		t.Errorf("event_count = %d, want 1 (old event should be outside window)", eventCount)
	}
	if p75LCP != 200.0 {
		t.Errorf("p75_lcp_ms = %v, want 200.0 (only recent event in window)", p75LCP)
	}
}

func TestQueryAggregates_Empty(t *testing.T) {
	db, err := initDB("")
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	results, err := queryAggregates(db, "")
	if err != nil {
		t.Fatalf("queryAggregates: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected empty slice, got %d results", len(results))
	}
	if results == nil {
		t.Error("expected non-nil empty slice")
	}
}

func TestQueryAggregates_All(t *testing.T) {
	db, err := initDB("")
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	now := time.Now()
	pages := []struct {
		siteID  string
		pageURL string
		lcpMs   float64
		session string
		ts      time.Time
	}{
		{"site-a", "https://a.com/p1", 100, "s1", now.Add(-2 * time.Second)},
		{"site-a", "https://a.com/p1", 300, "s2", now.Add(-1 * time.Second)},
		{"site-b", "https://b.com/home", 200, "s3", now},
	}

	for _, p := range pages {
		ev := Event{SiteID: p.siteID, PageURL: p.pageURL, LCPMs: p.lcpMs, Timestamp: p.ts.Format(time.RFC3339), SessionID: p.session}
		data, _ := json.Marshal(ev)
		if err := processRecord(db, &kgo.Record{Value: data}); err != nil {
			t.Fatalf("processRecord: %v", err)
		}
	}

	results, err := queryAggregates(db, "")
	if err != nil {
		t.Fatalf("queryAggregates: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(results))
	}

	byKey := make(map[string]aggregateRow)
	for _, r := range results {
		byKey[r.SiteID+"|"+r.PageURL] = r
	}

	r1 := byKey["site-a|https://a.com/p1"]
	if r1.EventCount != 2 {
		t.Errorf("site-a/p1: got count=%d, want count=2", r1.EventCount)
	}

	r2 := byKey["site-b|https://b.com/home"]
	if r2.EventCount != 1 {
		t.Errorf("site-b/home: got count=%d, want count=1", r2.EventCount)
	}
}

func TestQueryAggregates_FilterBySite(t *testing.T) {
	db, err := initDB("")
	if err != nil {
		t.Fatalf("initDB: %v", err)
	}
	defer db.Close()

	now := time.Now()
	for i, spec := range []struct{ site, page string }{
		{"site-x", "https://x.com/a"},
		{"site-x", "https://x.com/b"},
		{"site-y", "https://y.com/c"},
	} {
		ev := Event{
			SiteID: spec.site, PageURL: spec.page, LCPMs: float64(100 + i*10),
			Timestamp: now.Add(-time.Duration(i)*time.Second).Format(time.RFC3339), SessionID: fmt.Sprintf("s%d", i),
		}
		data, _ := json.Marshal(ev)
		if err := processRecord(db, &kgo.Record{Value: data}); err != nil {
			t.Fatalf("processRecord: %v", err)
		}
	}

	results, err := queryAggregates(db, "site-x")
	if err != nil {
		t.Fatalf("queryAggregates: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 rows for site-x, got %d", len(results))
	}
	for _, r := range results {
		if r.SiteID != "site-x" {
			t.Errorf("expected site-x, got %s", r.SiteID)
		}
	}

	results, err = queryAggregates(db, "nonexistent")
	if err != nil {
		t.Fatalf("queryAggregates: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 rows for nonexistent site, got %d", len(results))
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

	results, err := queryAggregates(db, fixedSite)
	if err != nil {
		t.Fatalf("queryAggregates: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("no aggregate rows found")
	}
	var found aggregateRow
	for _, r := range results {
		if r.PageURL == fixedPage {
			found = r
			break
		}
	}
	if found.PageURL == "" {
		t.Fatalf("no aggregate row for page %s", fixedPage)
	}

	if found.EventCount != int64(produced) {
		t.Errorf("event_count = %d, want %d", found.EventCount, produced)
	}

	expectedP75 := percentile([]float64{100, 200, 300, 400, 500}, 0.75)
	if math.Abs(found.P75LCPMs-expectedP75) > 0.01 {
		t.Errorf("p75_lcp_ms = %v, want %v", found.P75LCPMs, expectedP75)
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

	now := time.Now()
	lcpValues := []float64{100, 200, 300, 400, 500}
	for i, lcp := range lcpValues {
		event := Event{
			SiteID:    siteID,
			PageURL:   pageURL,
			LCPMs:     lcp,
			Timestamp:  now.Add(-time.Duration(len(lcpValues)-i) * time.Second).Format(time.RFC3339),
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
