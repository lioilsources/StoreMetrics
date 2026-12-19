package search

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lioilsources/store-metrics/internal/db"
)

// Bing reads Bing Webmaster Tools through its JSON API with the user's API key (Settings > API Access).
// Microsoft retired the SOAP and POX variants on 2026-08-31; the JSON endpoint is used here. If it stops
// working, the run logs the HTTP error and the other sources go on.
type Bing struct {
	Key  string
	Base string // default https://ssl.bing.com/webmaster/api.svc/json/
	HTTP *http.Client
}

func (b *Bing) get(method, site string) ([]json.RawMessage, error) {
	if b.Key == "" {
		return nil, errors.New("BING_API_KEY not set")
	}
	base := b.Base
	if base == "" {
		base = "https://ssl.bing.com/webmaster/api.svc/json/"
	}
	u := base + method + "?" + url.Values{"siteUrl": {site}, "apikey": {b.Key}}.Encode()
	resp, err := b.HTTP.Get(u)
	if err != nil {
		// The error text contains the URL with the key; never log it.
		return nil, fmt.Errorf("bing %s: request failed", method)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bing %s %d: %.300s", method, resp.StatusCode, body)
	}
	return parseD(body)
}

func parseD(body []byte) ([]json.RawMessage, error) {
	var r struct {
		D []json.RawMessage `json:"d"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("bing: %w", err)
	}
	return r.D, nil
}

var msDate = regexp.MustCompile(`^/Date\((-?\d+)([+-]\d{4})?\)/$`)

// ParseMSDate parses "/Date(1700000000000-0800)/" into the calendar date in the given offset.
func ParseMSDate(s string) (time.Time, error) {
	m := msDate.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, fmt.Errorf("bing date %q", s)
	}
	ms, _ := strconv.ParseInt(m[1], 10, 64)
	t := time.UnixMilli(ms).UTC()
	if m[2] != "" {
		h, _ := strconv.Atoi(m[2][1:3])
		mi, _ := strconv.Atoi(m[2][3:])
		off := h*3600 + mi*60
		if m[2][0] == '-' {
			off = -off
		}
		t = t.Add(time.Duration(off) * time.Second)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), nil
}

type bingStat struct {
	Date                  string  `json:"Date"`
	Query                 string  `json:"Query"`
	Clicks                float64 `json:"Clicks"`
	Impressions           float64 `json:"Impressions"`
	AvgImpressionPosition float64 `json:"AvgImpressionPosition"`
}

// ParseBingStats converts GetRankAndTrafficStats (kind total), GetPageStats (kind page, Query = page URL)
// and GetQueryStats (kind query) items into rows.
func ParseBingStats(items []json.RawMessage, kind string) ([]db.SearchRow, error) {
	out := make([]db.SearchRow, 0, len(items))
	for _, it := range items {
		var s bingStat
		if err := json.Unmarshal(it, &s); err != nil {
			return nil, err
		}
		d, err := ParseMSDate(s.Date)
		if err != nil {
			return nil, err
		}
		r := db.SearchRow{Date: d, Clicks: int(s.Clicks), Impressions: int(s.Impressions)}
		if s.AvgImpressionPosition > 0 {
			p := s.AvgImpressionPosition
			r.Position = &p
		}
		switch kind {
		case "page":
			r.Page = s.Query
		case "query":
			r.Query = s.Query
		}
		out = append(out, r)
	}
	return out, nil
}

var bingMethod = map[string]string{"total": "GetRankAndTrafficStats", "page": "GetPageStats", "query": "GetQueryStats"}

// Stats returns rows of kind total (daily), page or query (Bing's weekly buckets) for the last months Bing keeps.
func (b *Bing) Stats(site, kind string) ([]db.SearchRow, error) {
	items, err := b.get(bingMethod[kind], site)
	if err != nil {
		return nil, err
	}
	return ParseBingStats(items, kind)
}

// Crawl returns the numeric counters (InIndex, CrawledPages, CrawlErrors, …) of the latest GetCrawlStats day,
// keyed in snake_case (in_index, crawled_pages, crawl_errors).
func (b *Bing) Crawl(site string) (time.Time, map[string]int, error) {
	items, err := b.get("GetCrawlStats", site)
	if err != nil {
		return time.Time{}, nil, err
	}
	return ParseCrawl(items)
}

func ParseCrawl(items []json.RawMessage) (time.Time, map[string]int, error) {
	var day time.Time
	var latest map[string]any
	for _, it := range items {
		var m map[string]any
		if err := json.Unmarshal(it, &m); err != nil {
			return day, nil, err
		}
		ds, _ := m["Date"].(string)
		d, err := ParseMSDate(ds)
		if err != nil {
			return day, nil, err
		}
		if latest == nil || d.After(day) {
			day, latest = d, m
		}
	}
	if latest == nil {
		return day, nil, errors.New("bing crawl stats: empty")
	}
	out := map[string]int{}
	for k, v := range latest {
		if f, ok := v.(float64); ok {
			out[snake(k)] = int(f)
		}
	}
	return day, out, nil
}

func snake(s string) string {
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		if unicode.IsUpper(r) {
			if i > 0 && (unicode.IsLower(rs[i-1]) || (i+1 < len(rs) && unicode.IsLower(rs[i+1]))) {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
