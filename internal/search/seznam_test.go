package search

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func seznamServer(t *testing.T, status int, body string, check func(*http.Request)) *Seznam {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if check != nil {
			check(r)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &Seznam{Key: "test-key", Base: srv.URL, HTTP: srv.Client()}
}

func TestSeznamDocuments(t *testing.T) {
	s := seznamServer(t, 200, `{"content":{"count":700,"urls":["https://olin.now/"]},"redirect":{"count":3,"urls":[]},"index":{"count":0,"urls":null},"error":{"count":225,"urls":["https://olin.now/a","https://olin.now/b"]}}`,
		func(r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/web/documents" || r.URL.Query().Get("key") != "test-key" {
				t.Errorf("request %s %s", r.Method, r.URL.Path)
			}
		})
	d, err := s.Documents()
	if err != nil {
		t.Fatal(err)
	}
	c := d.Counts()
	if len(c) != 4 || c["content"] != 700 || c["redirect"] != 3 || c["index"] != 0 || c["error"] != 225 || len(d.Error.URLs) != 2 {
		t.Fatalf("%v %+v", c, d.Error)
	}
}

func TestSeznamHistory(t *testing.T) {
	s := seznamServer(t, 200, `[{"date":"2026-12-18","counts":{"error":225,"downloaded":700,"redirected":3,"indexed":410}},{"date":"2026-12-19T00:00:00+01:00","counts":{"error":220,"indexed":null}}]`,
		func(r *http.Request) {
			if q := r.URL.Query(); q.Get("date_from") != "2026-12-01" || q.Get("date_to") != "2026-12-19" {
				t.Errorf("range %s..%s", q.Get("date_from"), q.Get("date_to"))
			}
		})
	h, err := s.History(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC))
	if err != nil || len(h) != 2 || h[0].Counts["indexed"] != 410 || h[1].Date.Format(time.DateOnly) != "2026-12-19" || len(h[1].Counts) != 1 {
		t.Fatal(err, h)
	}
	if _, err := ParseSeznamHistory([]byte(`[{"date":"x"}]`)); err == nil {
		t.Fatal("bad date should fail")
	}
}

func TestSeznamNoDataAndErrors(t *testing.T) {
	if d, err := seznamServer(t, 204, "", nil).Documents(); d != nil || err != nil {
		t.Fatal("204 means no data", d, err)
	}
	if _, err := seznamServer(t, 200, `{}`, nil).Documents(); err == nil {
		t.Fatal("an answer without groups should fail")
	}
	_, err := seznamServer(t, 403, `{"title":"Forbidden","description":"key test-key is wrong","type":"auth","status":403}`, nil).Documents()
	if err == nil || !strings.Contains(err.Error(), "403: Forbidden") || strings.Contains(err.Error(), "test-key") {
		t.Fatal(err)
	}
	s := seznamServer(t, 200, "", nil)
	s.Base = "http://127.0.0.1:1"
	if _, err := s.Documents(); err == nil || strings.Contains(err.Error(), "test-key") {
		t.Fatal(err)
	}
	if _, err := (&Seznam{}).Documents(); err == nil {
		t.Fatal("missing key should fail")
	}
}
