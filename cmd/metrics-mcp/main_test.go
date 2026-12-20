package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeQ struct {
	store string
	since time.Time
	// last search call
	engine, site, kind string
}

func (f *fakeQ) SearchDaily(_ context.Context, engine, site, kind string, since time.Time) ([]map[string]any, error) {
	f.engine, f.site, f.kind, f.since = engine, site, kind, since
	return []map[string]any{{"date": "2026-11-27", "engine": "google", "site": "olin.now", "clicks": int32(3)}}, nil
}

func (f *fakeQ) SearchIndex(_ context.Context, engine, site string, since time.Time) ([]map[string]any, error) {
	f.engine, f.site, f.kind, f.since = engine, site, "index", since
	return []map[string]any{{"state": "Submitted and indexed", "pages": int32(40)}}, nil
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
	if n := len(out["result"].(map[string]any)["tools"].([]any)); n != 7 {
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

func TestSearchTools(t *testing.T) {
	q := &fakeQ{}
	h := newTestServer(q).handler()
	_, out := post(t, h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_daily","arguments":{"engine":"google","site":"olin.now"}}}`)
	res := out["result"].(map[string]any)
	if res["isError"] == true || q.kind != "total" || q.engine != "google" || q.site != "olin.now" || q.since.Format("2006-01-02") != "2026-08-30" {
		t.Fatalf("%v %+v", res, q)
	}
	_, out = post(t, h, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_daily","arguments":{"kind":"query","since":"2026-11-01"}}}`)
	if q.kind != "query" || q.since.Format("2006-01-02") != "2026-11-01" {
		t.Fatalf("%+v", q)
	}
	_, out = post(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_daily","arguments":{"kind":"words"}}}`)
	if out["result"].(map[string]any)["isError"] != true {
		t.Fatal("bad kind should be a tool error")
	}
	_, out = post(t, h, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search_daily","arguments":{"engine":"seznam"}}}`)
	if out["result"].(map[string]any)["isError"] != true {
		t.Fatal("bad engine should be a tool error")
	}
	_, out = post(t, h, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"search_index","arguments":{}}}`)
	if out["result"].(map[string]any)["isError"] == true || q.kind != "index" || q.since.Format("2006-01-02") != "2026-10-29" {
		t.Fatalf("%v %+v", out, q)
	}
}

func (f *fakeQ) SearchURLs(_ context.Context, engine, site, state string, limit int) ([]map[string]any, error) {
	return []map[string]any{{"engine": engine, "site": site, "state": state, "limit": limit}}, nil
}

func TestSeznamTools(t *testing.T) {
	q := &fakeQ{}
	s := &server{q: q}
	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		r, rerr := s.callTool(context.Background(), name, args)
		if rerr != nil {
			t.Fatal(rerr)
		}
		return r.(map[string]any)
	}
	r := call("search_urls", map[string]any{"engine": "seznam", "state": "error"})
	row := r["structuredContent"].(map[string]any)["rows"].([]map[string]any)[0]
	if row["engine"] != "seznam" || row["state"] != "error" || row["limit"] != 200 {
		t.Fatal(row)
	}
	if call("search_index", map[string]any{"engine": "seznam"})["isError"] != nil {
		t.Fatal("search_index should accept seznam")
	}
	for name, args := range map[string]map[string]any{
		"search_daily": {"engine": "seznam"}, "search_urls": {"limit": 5000.0},
	} {
		if call(name, args)["isError"] != true {
			t.Fatal(name, "should refuse", args)
		}
	}
}

func (f *fakeQ) PulseDaily(_ context.Context, since time.Time) ([]map[string]any, error) {
	f.kind, f.since = "pulse", since
	return []map[string]any{{"date": "2026-11-27", "app_id": "kirian", "opens": int64(4), "day_first": int64(2)}}, nil
}

func (f *fakeQ) PulseRetention(_ context.Context, since time.Time) ([]map[string]any, error) {
	f.kind, f.since = "retention", since
	return []map[string]any{{"install_week": "2026-11-23", "app_id": "kirian", "installs": int64(3)}}, nil
}

func TestPulseTools(t *testing.T) {
	q := &fakeQ{}
	s := newTestServer(q)
	for name, kind := range map[string]string{"pulse_daily": "pulse", "pulse_retention": "retention"} {
		r, rerr := s.callTool(context.Background(), name, map[string]any{"since": "2026-11-01"})
		if rerr != nil || r.(map[string]any)["isError"] != nil || q.kind != kind || q.since.Format("2006-01-02") != "2026-11-01" {
			t.Fatalf("%s: %v %v %+v", name, r, rerr, q)
		}
		r, _ = s.callTool(context.Background(), name, map[string]any{"since": "soon"})
		if r.(map[string]any)["isError"] != true {
			t.Fatal(name, "should refuse a bad since")
		}
	}
}

func TestPulseSQLSkipsTesters(t *testing.T) {
	for _, want := range []string{`NOT props @> '{"tester": true}'`, "NOT tester"} {
		if !strings.Contains(pulseDailySQL, want) {
			t.Fatalf("pulse_daily must contain %s", want)
		}
	}
}
