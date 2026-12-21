package steam

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestChangedDatesAndPaging(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "k" {
			t.Errorf("missing key")
		}
		switch r.URL.Path {
		case "/IPartnerFinancialsService/GetChangedDatesForPartner/v001/":
			if r.URL.Query().Get("highwatermark") != "5" {
				t.Errorf("highwatermark %q", r.URL.Query().Get("highwatermark"))
			}
			w.Write([]byte(`{"response":{"dates":["2026/12/19","2026/12/20"],"result_highwatermark":"9"}}`))
		case "/IPartnerFinancialsService/GetDetailedSales/v001/":
			if r.URL.Query().Get("date") != "2026/12/19" {
				t.Errorf("date %q", r.URL.Query().Get("date"))
			}
			switch r.URL.Query().Get("highwatermark_id") {
			case "0":
				w.Write([]byte(`{"response":{"results":[{"appid":5258090,"platform":"Windows","country_code":"CZ","net_units_sold":2,"gross_units_activated":2,"net_sales_usd":"16.20"}],"max_id":"77"}}`))
			case "77":
				w.Write([]byte(`{"response":{"results":[{"primary_appid":5258090,"appid":5258091,"platform":"Windows","country_code":"cz","net_units_sold":1,"gross_units_activated":0,"net_sales_usd":"8.10"},{"appid":1,"platform":"Linux","country_code":"US","net_units_sold":1,"net_sales_usd":"1"}],"max_id":"78"}}`))
			default:
				w.Write([]byte(`{"response":{"results":[],"max_id":"78"}}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := New("k")
	if err != nil {
		t.Fatal(err)
	}
	c.WithBase(srv.URL)

	days, hwm, err := c.ChangedDates("5")
	if err != nil {
		t.Fatal(err)
	}
	if hwm != "9" || len(days) != 2 || !days[0].Equal(time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("days %v hwm %q", days, hwm)
	}

	lines, err := c.DetailedSales(days[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 {
		t.Fatalf("lines %d", len(lines))
	}
	rows, skipped := Rows(days[0], lines, func(id int64) string {
		if id == 5258090 {
			return "kirian"
		}
		return ""
	})
	if skipped != 1 || len(rows) != 1 {
		t.Fatalf("rows %+v skipped %d", rows, skipped)
	}
	r := rows[0]
	if r.Store != "steam" || r.AppID != "kirian" || r.Country != "CZ" || r.Device != "Windows" || r.Units != 3 || r.Downloads != 2 || r.ProceedsCcy != "USD" {
		t.Fatalf("row %+v", r)
	}
	if r.Proceeds < 24.29 || r.Proceeds > 24.31 {
		t.Fatalf("proceeds %v", r.Proceeds)
	}
}

func TestNewNeedsKey(t *testing.T) {
	if _, err := New(""); err == nil {
		t.Fatal("expected error")
	}
}
