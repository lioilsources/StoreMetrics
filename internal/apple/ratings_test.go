package apple

import (
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseLookup(t *testing.T) {
	l, ok, err := ParseLookup([]byte(`{"resultCount":1,"results":[{"trackId":6808586613,"averageUserRating":4.5,"userRatingCount":12}]}`))
	if err != nil || !ok || l != (Lookup{TrackID: 6808586613, Avg: 4.5, Count: 12}) {
		t.Fatalf("got %+v %v %v", l, ok, err)
	}
	if _, ok, err := ParseLookup([]byte(`{"resultCount":0,"results":[]}`)); ok || err != nil {
		t.Fatalf("empty result: ok=%v err=%v", ok, err)
	}
	if _, _, err := ParseLookup([]byte(`<html>`)); err == nil {
		t.Fatal("bad body must fail")
	}
}

func TestPublicLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lookup" || r.URL.Query().Get("country") != "cz" {
			http.Error(w, "bad", 400)
			return
		}
		if r.URL.Query().Get("bundleId") == "com.ol1n.puff" || r.URL.Query().Get("id") == "6808586613" {
			w.Write([]byte(`{"results":[{"trackId":6808586613,"averageUserRating":5,"userRatingCount":1}]}`))
			return
		}
		w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()
	p := &Public{HTTP: srv.Client(), Base: srv.URL}
	l, ok, err := p.ByBundle("com.ol1n.puff", "cz")
	if err != nil || !ok || l.TrackID != 6808586613 {
		t.Fatalf("ByBundle: %+v %v %v", l, ok, err)
	}
	if l, ok, err := p.ByID(6808586613, "cz"); err != nil || !ok || l.Count != 1 {
		t.Fatalf("ByID: %+v %v %v", l, ok, err)
	}
	if _, ok, _ := p.ByBundle("com.ol1n.none", "cz"); ok {
		t.Fatal("unknown bundle must not be ok")
	}
	if _, _, err := p.ByID(1, "de"); err == nil {
		t.Fatal("HTTP error must be returned")
	}
}

func TestBundleIDs(t *testing.T) {
	if got := BundleIDs([]string{"ol1npuff", "com.ol1n.puff"}); !slices.Equal(got, []string{"com.ol1n.puff"}) {
		t.Fatalf("got %v", got)
	}
}

func TestParseCustomerReviews(t *testing.T) {
	b, err := os.ReadFile("testdata/customer_reviews.json")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ParseCustomerReviews(b, "kirian")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 {
		t.Fatalf("%d reviews, want 2 (rating 0 skipped)", len(rs))
	}
	a := rs[0]
	if a.ID != "r1" || a.Rating != 5 || a.Territory != "CZE" || a.Reply != "Díky!" || a.RepliedAt == nil ||
		!a.At.Equal(time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)) || a.Store != "apple" || a.AppID != "kirian" {
		t.Errorf("first review: %+v", a)
	}
	if rs[1].Reply != "" || rs[1].RepliedAt != nil {
		t.Errorf("second review has no reply: %+v", rs[1])
	}
	for _, r := range rs {
		if strings.Contains(r.Title+r.Body, "nick") {
			t.Error("nickname leaked")
		}
	}
}
