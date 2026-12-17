package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type fakeQ struct {
	store string
	since time.Time
}

func (f *fakeQ) MetricsDaily(_ context.Context, store string, since time.Time) ([]map[string]any, error) {
	f.store, f.since = store, since
	return []map[string]any{{"date": "2026-11-27", "store": "web", "app_id": "olin.now", "country": nil, "page_views": int32(12)}}, nil
}

func (f *fakeQ) CollectorStatus(context.Context) ([]map[string]any, error) {
	return []map[string]any{{"store": "apple", "last_day": "2026-11-26"}}, nil
}

func post(t *testing.T, h http.Handler, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body)))
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("bad json %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, out
}

func newTestServer(q querier) *server {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	return &server{q: q, log: slog.New(slog.NewTextHandler(io.Discard, nil)), now: func() time.Time { return now }}
}

func TestInitializeAndList(t *testing.T) {
	h := newTestServer(&fakeQ{}).handler()
	code, out := post(t, h, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if code != 200 || out["result"].(map[string]any)["protocolVersion"] != "2025-03-26" {
		t.Fatalf("initialize: %d %v", code, out)
	}
	code, _ = post(t, h, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if code != http.StatusAccepted {
		t.Fatalf("notification: %d", code)
	}
	_, out = post(t, h, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if n := len(out["result"].(map[string]any)["tools"].([]any)); n != 2 {
		t.Fatalf("tools: %d", n)
	}
}

func TestMetricsDaily(t *testing.T) {
	q := &fakeQ{}
	h := newTestServer(q).handler()
	_, out := post(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"metrics_daily","arguments":{"store":"web","since":"30"}}}`)
	res := out["result"].(map[string]any)
	if res["isError"] != nil {
		t.Fatalf("error: %v", res)
	}
	rows := res["structuredContent"].(map[string]any)["rows"].([]any)
	if len(rows) != 1 || q.store != "web" || !q.since.Equal(time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("rows=%v store=%q since=%v", rows, q.store, q.since)
	}
	if rows[0].(map[string]any)["country"] != nil {
		t.Fatalf("empty cell should be null")
	}
	_, out = post(t, h, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"metrics_daily","arguments":{"store":"x"}}}`)
	if out["result"].(map[string]any)["isError"] != true {
		t.Fatalf("bad store accepted: %v", out)
	}
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	for in, want := range map[any]string{nil: "2026-05-32", "2026-11-01": "2026-11-01", float64(7): "2026-11-21"} {
		got, err := parseSince(in, now)
		if err != nil {
			t.Fatal(err)
		}
		w, _ := time.Parse("2006-01-02", want)
		if want == "2026-05-32" {
			w = now.Truncate(24*time.Hour).AddDate(0, 0, -180)
		}
		if !got.Equal(w) {
			t.Fatalf("%v: got %v want %v", in, got, w)
		}
	}
	if _, err := parseSince("nope", now); err == nil {
		t.Fatal("want error")
	}
}

func TestMethods(t *testing.T) {
	h := newTestServer(&fakeQ{}).handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", rec.Code)
	}
	_, out := post(t, h, `{"jsonrpc":"2.0","id":5,"method":"nope"}`)
	if out["error"] == nil {
		t.Fatal("want method error")
	}
}
