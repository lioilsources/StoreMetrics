package revenuecat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClient(t *testing.T) {
	var filters []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk_test" {
			t.Errorf("auth header %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/projects":
			w.Write([]byte(`{"items":[{"id":"proj1"}],"next_page":null}`))
		case "/projects/proj1/apps":
			if r.URL.Query().Get("starting_after") == "" {
				w.Write([]byte(`{"items":[{"id":"app1","type":"app_store","app_store":{"bundle_id":"com.ol1n.Kiran"}}],"next_page":"/v2/projects/proj1/apps?starting_after=app1&limit=100"}`))
				return
			}
			w.Write([]byte(`{"items":[{"id":"app2","type":"play_store","play_store":{"package_name":"com.ab.kiran"}}],"next_page":null}`))
		case "/projects/proj1/products":
			w.Write([]byte(`{"items":[{"id":"prodA","app_id":"app1","store_identifier":"com.ol1n.pass.lifetime.kirian"},{"id":"prodB","app_id":"app2","store_identifier":"pass_lifetime"},{"id":"prodC","app_id":"app1","store_identifier":"com.ol1n.kiran.skin.galaga"}]}`))
		case "/projects/proj1/charts/revenue":
			q := r.URL.Query()
			if q.Get("resolution") != "0" || q.Get("selectors") != `{"revenue_type":"proceeds"}` || q.Get("start_date") != "2026-12-01" {
				t.Errorf("query %v", q)
			}
			filters = append(filters, q.Get("filters"))
			w.Write([]byte(`{"object":"chart_data","values":[
				{"cohort":1796083200,"measure":0,"value":13.99},{"cohort":1796083200,"measure":1,"value":2},
				{"cohort":1796169600,"measure":0,"value":0},{"cohort":1796169600,"measure":1,"value":0}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := New("sk_test")
	if err != nil {
		t.Fatal(err)
	}
	c.WithBase(srv.URL)
	p, err := c.Project()
	if err != nil || p != "proj1" {
		t.Fatal(p, err)
	}
	apps, err := c.Apps(p)
	if err != nil || len(apps) != 2 || apps[0].StoreID() != "com.ol1n.kiran" || apps[1].StoreID() != "com.ab.kiran" {
		t.Fatalf("%+v %v", apps, err)
	}
	prods, err := c.Products(p)
	if err != nil || !prods[0].IsPass() || !prods[1].IsPass() || prods[2].IsPass() {
		t.Fatalf("%+v %v", prods, err)
	}
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	days, err := c.Revenue(p, from, from.AddDate(0, 0, 1), map[string][]string{"product_id": {"prodA"}})
	if err != nil || len(days) != 2 || days[0].Proceeds != 13.99 || days[0].Transactions != 2 || !days[0].Date.Equal(from) {
		t.Fatalf("%+v %v", days, err)
	}
	if filters[0] != `[{"name":"product_id","values":["prodA"]}]` {
		t.Fatalf("filters %s", filters[0])
	}
}

func TestErrorsLeaveTheKeyOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		w.Write([]byte(`{"message":"missing permission charts_metrics:charts:read"}`))
	}))
	defer srv.Close()
	c, _ := New("sk_secret")
	c.WithBase(srv.URL)
	_, err := c.Project()
	if err == nil || strings.Contains(err.Error(), "sk_secret") || !strings.Contains(err.Error(), "403") {
		t.Fatal(err)
	}
	if _, err := New(""); err == nil {
		t.Fatal("empty key accepted")
	}
}

func TestRetryOn429(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		w.Write([]byte(`{"items":[{"id":"proj1"}]}`))
	}))
	defer srv.Close()
	c, _ := New("k")
	c.WithBase(srv.URL)
	var slept time.Duration
	c.sleep = func(d time.Duration) { slept += d }
	if p, err := c.Project(); err != nil || p != "proj1" || n != 2 || slept < 5*time.Second {
		t.Fatal(p, err, n, slept)
	}
}

func TestParseValuesBothShapes(t *testing.T) {
	var raw []json.RawMessage
	json.Unmarshal([]byte(`[[1796083200, 4.99, 1], [1796169600, 0, 0]]`), &raw)
	d, err := parseValues(raw)
	if err != nil || len(d) != 2 || d[0].Proceeds != 4.99 || d[0].Transactions != 1 || Any(d[1:]) {
		t.Fatal(d, err)
	}
	json.Unmarshal([]byte(`[{"cohort":1796083200,"measure":0,"segment":0,"value":3},{"cohort":1796083200,"measure":0,"segment":1,"value":3}]`), &raw)
	d, _ = parseValues(raw)
	if d[0].Proceeds != 3 {
		t.Fatal("segment counted twice", d)
	}
}

func TestRows(t *testing.T) {
	d1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	d2 := d1.AddDate(0, 0, 1)
	all := []Day{{d1, 18.98, 3}, {d2, 0.84, 1}}
	pass := []Day{{d1, 16.99, 1}, {d2, 0, 0}}
	rows := Rows("kirian", "app_store", all, pass)
	if len(rows) != 3 {
		t.Fatalf("%+v", rows)
	}
	if r := rows[0]; r.Source != "pass" || r.Units != 1 || r.Proceeds != 16.99 || r.Store != "revenuecat" || r.Device != "app_store" || r.ProceedsCcy != "USD" {
		t.Fatalf("%+v", r)
	}
	if r := rows[1]; r.Source != "other" || r.Units != 2 || r.Proceeds != 1.99 {
		t.Fatalf("%+v", r)
	}
	if r := rows[2]; r.Source != "other" || !r.Date.Equal(d2) || r.Proceeds != 0.84 {
		t.Fatalf("%+v", r)
	}
}
