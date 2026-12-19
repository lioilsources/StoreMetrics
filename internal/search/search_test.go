package search

import (
	"encoding/json"
	"testing"
)

func TestParseSites(t *testing.T) {
	s, err := ParseSites("olin.now=sc-domain:olin.now, ol1n.com=https://ol1n.com/")
	if err != nil || len(s) != 2 || s[0].Property != "sc-domain:olin.now" || s[1].App != "ol1n.com" || s[1].Property != "https://ol1n.com/" {
		t.Fatal(err, s)
	}
	if _, err := ParseSites("olin.now"); err == nil {
		t.Fatal("missing property should fail")
	}
}

func TestParseSitemap(t *testing.T) {
	p, c, err := ParseSitemap([]byte(`<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc> https://olin.now/ </loc></url><url><loc>https://olin.now/lexify.html</loc></url></urlset>`))
	if err != nil || len(p) != 2 || p[0] != "https://olin.now/" || len(c) != 0 {
		t.Fatal(err, p, c)
	}
	_, c, _ = ParseSitemap([]byte(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><sitemap><loc>https://olin.now/sitemap-1.xml</loc></sitemap></sitemapindex>`))
	if len(c) != 1 {
		t.Fatal(c)
	}
}

func TestParseAnalytics(t *testing.T) {
	b := []byte(`{"rows":[{"keys":["2026-12-10","lexify app","https://olin.now/lexify.html","cze","MOBILE"],"clicks":2,"impressions":40,"ctr":0.05,"position":7.5},
	 {"keys":["2026-12-10","x","https://olin.now/","usa","DESKTOP"],"clicks":0,"impressions":0,"position":0}],"responseAggregationType":"byPage"}`)
	rows, err := ParseAnalytics(b, gscDims["query"])
	if err != nil || len(rows) != 2 {
		t.Fatal(err, rows)
	}
	r := rows[0]
	if r.Date.Format("2006-01-02") != "2026-12-10" || r.Query != "lexify app" || r.Page != "https://olin.now/lexify.html" ||
		r.Country != "cze" || r.Device != "MOBILE" || r.Clicks != 2 || r.Impressions != 40 || r.Position == nil || *r.Position != 7.5 {
		t.Fatalf("%+v", r)
	}
	if rows[1].Position != nil {
		t.Fatal("no impressions should give no position")
	}
	if _, err := ParseAnalytics([]byte(`{"rows":[{"keys":["2026-12-10"]}]}`), gscDims["page"]); err == nil {
		t.Fatal("key count mismatch should fail")
	}
	if rows, err := ParseAnalytics([]byte(`{}`), gscDims["total"]); err != nil || len(rows) != 0 {
		t.Fatal(err, rows)
	}
}

func TestParseInspection(t *testing.T) {
	in, err := ParseInspection([]byte(`{"inspectionResult":{"indexStatusResult":{"verdict":"NEUTRAL","coverageState":"Crawled - currently not indexed","lastCrawlTime":"2026-12-01T10:00:00Z"}}}`))
	if err != nil || in.Verdict != "NEUTRAL" || in.Coverage != "Crawled - currently not indexed" || in.LastCrawl == nil {
		t.Fatal(err, in)
	}
	in, _ = ParseInspection([]byte(`{"inspectionResult":{"indexStatusResult":{"verdict":"NEUTRAL","coverageState":"URL is unknown to Google"}}}`))
	if in.LastCrawl != nil {
		t.Fatal("no crawl time")
	}
}

func TestParseMSDate(t *testing.T) {
	for in, want := range map[string]string{
		"/Date(1765353600000)/":      "2025-12-10",
		"/Date(1765324800000-0800)/": "2025-12-09",
		"/Date(1765324800000+0100)/": "2025-12-10",
	} {
		d, err := ParseMSDate(in)
		if err != nil || d.Format("2006-01-02") != want {
			t.Fatal(in, d, err)
		}
	}
	if _, err := ParseMSDate("2025-12-10"); err == nil {
		t.Fatal("bad format should fail")
	}
}

func TestParseBingStats(t *testing.T) {
	d, err := parseD([]byte(`{"d":[{"__type":"QueryStats:#Microsoft.Bing.Webmaster.Api","AvgClickPosition":3,"AvgImpressionPosition":4.5,"Clicks":1,"Date":"/Date(1765353600000)/","Impressions":12,"Query":"https://olin.now/lexify.html"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := ParseBingStats(d, "page")
	if err != nil || len(rows) != 1 || rows[0].Page != "https://olin.now/lexify.html" || rows[0].Query != "" || rows[0].Impressions != 12 || *rows[0].Position != 4.5 {
		t.Fatal(err, rows)
	}
	rows, _ = ParseBingStats(d, "query")
	if rows[0].Query == "" || rows[0].Page != "" {
		t.Fatal(rows)
	}
}

func TestParseCrawl(t *testing.T) {
	var items []json.RawMessage
	_ = json.Unmarshal([]byte(`[{"Date":"/Date(1765267200000)/","InIndex":10,"CrawledPages":3},{"Date":"/Date(1765353600000)/","InIndex":12,"CrawledPages":5,"CrawlErrors":1,"BlockedByRobotsTxt":0}]`), &items)
	day, m, err := ParseCrawl(items)
	if err != nil || day.Format("2006-01-02") != "2025-12-10" || m["in_index"] != 12 || m["crawled_pages"] != 5 || m["crawl_errors"] != 1 {
		t.Fatal(err, day, m)
	}
	if _, ok := m["blocked_by_robots_txt"]; !ok {
		t.Fatal(m)
	}
	if _, _, err := ParseCrawl(nil); err == nil {
		t.Fatal("empty should fail")
	}
}

// Combining page with country makes Google drop rows of small sites, so each breakdown has its own request.
func TestGSCKinds(t *testing.T) {
	for _, k := range GSCKinds {
		dims := gscDims[k]
		if len(dims) == 0 || dims[0] != "date" {
			t.Fatalf("%s: %v", k, dims)
		}
		if k != "query" && len(dims) > 2 {
			t.Fatalf("%s combines dimensions: %v", k, dims)
		}
	}
	if len(GSCKinds) != len(gscDims) {
		t.Fatal("GSCKinds and gscDims differ")
	}
}
