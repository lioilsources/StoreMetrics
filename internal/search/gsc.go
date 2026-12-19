package search

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/lioilsources/store-metrics/internal/db"
)

// ScopeGSC is the read-only Search Console scope (search analytics and URL Inspection).
const ScopeGSC = "https://www.googleapis.com/auth/webmasters.readonly"

const gscBase = "https://searchconsole.googleapis.com"

// GSC calls the Search Console API with a service-account token. The service account must be added as a
// user (restricted is enough) of each property in Search Console.
type GSC struct {
	Token func() (string, error)
	HTTP  *http.Client
}

func (g *GSC) post(u string, body any) ([]byte, error) {
	tok, err := g.Token()
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", u, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("search console %d: %.300s", resp.StatusCode, out)
	}
	return out, nil
}

// GSCKinds are the kinds loaded from Search Console, in load order.
var GSCKinds = []string{"total", "page", "country", "device", "query"}

// Dimensions per kind (date always first). Page, country and device are read separately: for a small site
// Google silently drops most rows once page is combined with country (olin.now, 2026-12: 36 of 210 impressions left).
var gscDims = map[string][]string{
	"total":   {"date"},
	"page":    {"date", "page"},
	"country": {"date", "country"},
	"device":  {"date", "device"},
	"query":   {"date", "query", "page", "country", "device"},
}

const gscPageSize = 25000

// Analytics returns rows of one of GSCKinds between from and to (inclusive), all pages.
// dataState "all" includes the fresh, not yet final days; the collector re-reads the last days every run.
func (g *GSC) Analytics(property, kind string, from, to time.Time) ([]db.SearchRow, error) {
	dims, ok := gscDims[kind]
	if !ok {
		return nil, fmt.Errorf("unknown kind %q", kind)
	}
	u := gscBase + "/webmasters/v3/sites/" + url.PathEscape(property) + "/searchAnalytics/query"
	var all []db.SearchRow
	for start := 0; ; start += gscPageSize {
		b, err := g.post(u, map[string]any{
			"startDate": from.Format("2006-01-02"), "endDate": to.Format("2006-01-02"),
			"dimensions": dims, "type": "web", "dataState": "all",
			"rowLimit": gscPageSize, "startRow": start,
		})
		if err != nil {
			return nil, err
		}
		rows, err := ParseAnalytics(b, dims)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
		if len(rows) < gscPageSize {
			return all, nil
		}
	}
}

// ParseAnalytics decodes a searchAnalytics.query response; dims gives the order of keys.
func ParseAnalytics(b []byte, dims []string) ([]db.SearchRow, error) {
	var r struct {
		Rows []struct {
			Keys        []string `json:"keys"`
			Clicks      float64  `json:"clicks"`
			Impressions float64  `json:"impressions"`
			Position    float64  `json:"position"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	out := make([]db.SearchRow, 0, len(r.Rows))
	for _, x := range r.Rows {
		if len(x.Keys) != len(dims) {
			return nil, fmt.Errorf("search console: %d keys for %d dimensions", len(x.Keys), len(dims))
		}
		row := db.SearchRow{Clicks: int(x.Clicks), Impressions: int(x.Impressions)}
		if x.Impressions > 0 {
			p := x.Position
			row.Position = &p
		}
		for i, d := range dims {
			k := x.Keys[i]
			switch d {
			case "date":
				t, err := time.Parse("2006-01-02", k)
				if err != nil {
					return nil, err
				}
				row.Date = t
			case "query":
				row.Query = k
			case "page":
				row.Page = k
			case "country":
				row.Country = k
			case "device":
				row.Device = k
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// Inspection is the index status of one URL.
type Inspection struct {
	Verdict   string
	Coverage  string
	LastCrawl *time.Time
}

// Inspect runs URL Inspection for one URL of property (quota: 2000 per day and property).
func (g *GSC) Inspect(property, pageURL string) (Inspection, error) {
	b, err := g.post(gscBase+"/v1/urlInspection/index:inspect", map[string]string{"inspectionUrl": pageURL, "siteUrl": property})
	if err != nil {
		return Inspection{}, err
	}
	return ParseInspection(b)
}

func ParseInspection(b []byte) (Inspection, error) {
	var r struct {
		InspectionResult struct {
			IndexStatusResult struct {
				Verdict       string `json:"verdict"`
				CoverageState string `json:"coverageState"`
				LastCrawlTime string `json:"lastCrawlTime"`
			} `json:"indexStatusResult"`
		} `json:"inspectionResult"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Inspection{}, err
	}
	s := r.InspectionResult.IndexStatusResult
	in := Inspection{Verdict: s.Verdict, Coverage: s.CoverageState}
	if t, err := time.Parse(time.RFC3339, s.LastCrawlTime); err == nil {
		in.LastCrawl = &t
	}
	return in, nil
}
