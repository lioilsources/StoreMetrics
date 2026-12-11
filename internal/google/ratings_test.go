package google

import (
	"testing"
	"time"
)

func TestClassifyRatings(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pkg     string
		month   string
		country bool
		ok      bool
	}{
		{"stats/ratings/ratings_com.ab.kiran_202612_overview.csv", "com.ab.kiran", "2026-12", false, true},
		{"stats/ratings/ratings_com.ol1n.kaceny_202611_country.csv", "com.ol1n.kaceny", "2026-11", true, true},
		{"stats/ratings/ratings_com.ab.kiran_202612_app_version.csv", "", "", false, false},
		{"stats/installs/installs_com.ab.kiran_202612_country.csv", "", "", false, false},
	} {
		pkg, m, c, ok := ClassifyRatings(tc.name)
		if ok != tc.ok || pkg != tc.pkg || c != tc.country || (ok && m.Format("2006-01") != tc.month) {
			t.Errorf("%s: %q %v %v %v", tc.name, pkg, m, c, ok)
		}
	}
}

func TestParseRatings(t *testing.T) {
	csv := "\xEF\xBB\xBFDate,Package Name,Country,Daily Average Rating,Total Average Rating\n" +
		"2026-12-01,com.ab.kiran,CZ,NA,4.50\n2026-12-02,com.ab.kiran,CZ,5.00,4.55\n2026-12-03,com.ab.kiran,SK,NA,NA\n"
	rows, err := ParseRatings("kirian", []byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("%d rows, want 2 (no number at all is skipped)", len(rows))
	}
	if r := rows[0]; r.Country != "CZ" || r.DailyAvg != nil || *r.Avg != 4.5 || r.Count != nil || r.AppID != "kirian" {
		t.Errorf("row 0: %+v", r)
	}
	if r := rows[1]; *r.DailyAvg != 5 || !r.Date.Equal(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("row 1: %+v", r)
	}
	over, _ := ParseRatings("kirian", []byte("Date,Package Name,Daily Average Rating,Total Average Rating\n2026-12-02,com.ab.kiran,4.00,4.20\n"))
	if len(over) != 1 || over[0].Country != "" {
		t.Errorf("overview: %+v", over)
	}
}

func TestParseReviews(t *testing.T) {
	body := `{"reviews":[
 {"reviewId":"g1","authorName":"Name Must Not Be Kept","comments":[
   {"userComment":{"text":"Skvělé\tHraju denně","lastModified":{"seconds":"1764900000"},"starRating":4,"reviewerLanguage":"cs","appVersionName":"2.10.7"}},
   {"developerComment":{"text":"Díky","lastModified":{"seconds":"1764990000"}}}]},
 {"reviewId":"g2","comments":[{"userComment":{"text":" bez titulku ","lastModified":{"seconds":"1764900000"},"starRating":1}}]},
 {"reviewId":"g3","comments":[]}],
 "tokenPagination":{"nextPageToken":"p2"}}`
	rs, next, err := ParseReviews([]byte(body), "kirian")
	if err != nil {
		t.Fatal(err)
	}
	if next != "p2" || len(rs) != 2 {
		t.Fatalf("next %q, %d reviews", next, len(rs))
	}
	a := rs[0]
	if a.Title != "Skvělé" || a.Body != "Hraju denně" || a.Rating != 4 || a.Lang != "cs" || a.AppVersion != "2.10.7" ||
		a.Reply != "Díky" || a.RepliedAt == nil || !a.At.Equal(time.Unix(1764900000, 0)) {
		t.Errorf("first: %+v", a)
	}
	if b := rs[1]; b.Title != "" || b.Body != "bez titulku" || b.Reply != "" {
		t.Errorf("second: %+v", b)
	}
}
