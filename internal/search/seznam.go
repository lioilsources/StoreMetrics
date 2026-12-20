package search

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Seznam reads Seznam Webmaster through its API. The key belongs to one account and one website, so there is
// no site parameter. The API covers crawling and indexing only, no queries or clicks.
// Limits: 5 requests per second, 100 per minute.
type Seznam struct {
	Key  string
	Base string // default https://reporter.seznam.cz/wm-api
	HTTP *http.Client
}

// SeznamGroup is a number of documents with sample URLs.
type SeznamGroup struct {
	Count int      `json:"count"`
	URLs  []string `json:"urls"`
}

// SeznamDocs is the current state of the website's documents.
type SeznamDocs struct {
	Content  *SeznamGroup `json:"content"`
	Redirect *SeznamGroup `json:"redirect"`
	Index    *SeznamGroup `json:"index"`
	Error    *SeznamGroup `json:"error"`
}

// Counts returns the groups the answer contains, keyed by state.
func (d SeznamDocs) Counts() map[string]int {
	m := map[string]int{}
	for k, g := range map[string]*SeznamGroup{"content": d.Content, "redirect": d.Redirect, "index": d.Index, "error": d.Error} {
		if g != nil {
			m[k] = g.Count
		}
	}
	return m
}

// SeznamDay is one day of the documents history.
type SeznamDay struct {
	Date   time.Time
	Counts map[string]int
}

// get returns nil without an error when Seznam has no data (204).
func (s *Seznam) get(path string, q url.Values) ([]byte, error) {
	if s.Key == "" {
		return nil, errors.New("SEZNAM_API_KEY not set")
	}
	base := s.Base
	if base == "" {
		base = "https://reporter.seznam.cz/wm-api"
	}
	if q == nil {
		q = url.Values{}
	}
	q.Set("key", s.Key)
	resp, err := s.HTTP.Get(base + path + "?" + q.Encode())
	if err != nil {
		// The error text contains the URL with the key; never log it.
		return nil, fmt.Errorf("seznam %s: request failed", path)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, fmt.Errorf("seznam %s: reading the answer failed", path)
	}
	if resp.StatusCode != http.StatusOK {
		// Only title and type: the description could repeat the request with the key.
		var p struct {
			Title string `json:"title"`
			Type  string `json:"type"`
		}
		_ = json.Unmarshal(body, &p)
		return nil, fmt.Errorf("seznam %s %d: %.100s %.100s", path, resp.StatusCode, p.Title, p.Type)
	}
	return body, nil
}

// Documents returns the current counts; nil when Seznam has no data yet.
func (s *Seznam) Documents() (*SeznamDocs, error) {
	b, err := s.get("/web/documents", nil)
	if err != nil || b == nil {
		return nil, err
	}
	var d SeznamDocs
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("seznam documents: %w", err)
	}
	if len(d.Counts()) == 0 {
		return nil, errors.New("seznam documents: no known group in the answer")
	}
	return &d, nil
}

// History returns the daily counts (indexed, downloaded, redirected, error) between from and to.
func (s *Seznam) History(from, to time.Time) ([]SeznamDay, error) {
	b, err := s.get("/web/documents-history", url.Values{
		"date_from": {from.Format(time.DateOnly)}, "date_to": {to.Format(time.DateOnly)}})
	if err != nil || b == nil {
		return nil, err
	}
	return ParseSeznamHistory(b)
}

func ParseSeznamHistory(b []byte) ([]SeznamDay, error) {
	var in []struct {
		Date   string          `json:"date"`
		Counts map[string]*int `json:"counts"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("seznam history: %w", err)
	}
	out := make([]SeznamDay, 0, len(in))
	for _, h := range in {
		if len(h.Date) < 10 {
			return nil, fmt.Errorf("seznam history: date %q", h.Date)
		}
		d, err := time.Parse(time.DateOnly, h.Date[:10]) // a timestamp is cut to its calendar date
		if err != nil {
			return nil, fmt.Errorf("seznam history: date %q", h.Date)
		}
		day := SeznamDay{Date: d, Counts: map[string]int{}}
		for k, n := range h.Counts {
			if n != nil {
				day.Counts[k] = *n
			}
		}
		out = append(out, day)
	}
	return out, nil
}
