// Package revenuecat reads daily in-app purchase proceeds from the RevenueCat REST API v2 (Charts).
// It needs a read-only secret API key v2 (project settings > API keys) with Charts metrics and
// Project configuration read access.
//
// Flow: the project's apps and products give the RevenueCat app of every apps.yaml app and which
// products are Ol1n Pass (store identifier com.ol1n.pass.* on the App Store, pass_* on Google Play).
// The revenue chart (resolution day, revenue_type proceeds) is read once for the whole project; when the
// window has any revenue, it is read again per RevenueCat app, all products and Pass products only.
// Charts allow 25 requests a minute, so calls are paced.
//
// Rows go into metrics_daily with store "revenuecat", kind "purchases": device = RevenueCat store
// (app_store, play_store), source = pass | other, units = revenue-generating transactions (minus refunds),
// proceeds = USD after the store's commission and taxes. App Store and Google Play reports already hold the
// same purchases (store apple and google), so never add the two up; Pass is the part only RevenueCat splits.
package revenuecat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lioilsources/store-metrics/internal/db"
)

// Kind is the metrics_daily kind for RevenueCat purchases.
const Kind = "purchases"

const defaultBase = "https://api.revenuecat.com/v2"

type Client struct {
	key   string
	base  string
	http  *http.Client
	pace  time.Duration
	last  time.Time
	sleep func(time.Duration)
}

func New(key string) (*Client, error) {
	if key == "" {
		return nil, errors.New("RC_STATS_KEY not set")
	}
	return &Client{key: key, base: defaultBase, http: &http.Client{Timeout: 60 * time.Second},
		pace: 2600 * time.Millisecond, sleep: time.Sleep}, nil
}

// WithBase points the client at another host and drops the pacing (tests).
func (c *Client) WithBase(base string) *Client {
	c.base = strings.TrimRight(base, "/")
	c.pace = 0
	return c
}

func (c *Client) get(path string, q url.Values, out any) error {
	for attempt := 0; ; attempt++ {
		if wait := c.pace - time.Since(c.last); wait > 0 {
			c.sleep(wait)
		}
		c.last = time.Now()
		u := c.base + path
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.key)
		resp, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("revenuecat %s: request failed", path)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < 4 {
			s, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			c.sleep(time.Duration(max(s, 5)) * time.Second)
			continue
		}
		if resp.StatusCode != 200 {
			var e struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(b, &e)
			return fmt.Errorf("revenuecat %s: HTTP %d %s", path, resp.StatusCode, e.Message)
		}
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("revenuecat %s: %w", path, err)
		}
		return nil
	}
}

// list follows next_page of a v2 list endpoint.
func list[T any](c *Client, path string) ([]T, error) {
	var all []T
	q := url.Values{"limit": {"100"}}
	for page := 0; page < 100; page++ {
		var r struct {
			Items    []T    `json:"items"`
			NextPage string `json:"next_page"`
		}
		if err := c.get(path, q, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Items...)
		if r.NextPage == "" {
			return all, nil
		}
		n, err := url.Parse(r.NextPage)
		if err != nil {
			return nil, err
		}
		q = n.Query()
	}
	return nil, fmt.Errorf("revenuecat %s: too many pages", path)
}

// Project is the first project the key sees (a key belongs to one project).
func (c *Client) Project() (string, error) {
	ps, err := list[struct {
		ID string `json:"id"`
	}](c, "/projects")
	if err != nil {
		return "", err
	}
	if len(ps) == 0 {
		return "", errors.New("revenuecat: the key sees no project")
	}
	return ps[0].ID, nil
}

// App is a RevenueCat app: one app in one store.
type App struct {
	ID       string `json:"id"`
	Type     string `json:"type"` // app_store, play_store, test_store, …
	AppStore *struct {
		BundleID string `json:"bundle_id"`
	} `json:"app_store"`
	PlayStore *struct {
		PackageName string `json:"package_name"`
	} `json:"play_store"`
}

// StoreID is the bundle id or package name, lower case.
func (a App) StoreID() string {
	switch {
	case a.AppStore != nil:
		return strings.ToLower(a.AppStore.BundleID)
	case a.PlayStore != nil:
		return strings.ToLower(a.PlayStore.PackageName)
	}
	return ""
}

func (c *Client) Apps(project string) ([]App, error) {
	return list[App](c, "/projects/"+project+"/apps")
}

// Product is a RevenueCat product of one app.
type Product struct {
	ID              string `json:"id"`
	AppID           string `json:"app_id"`
	StoreIdentifier string `json:"store_identifier"`
}

// IsPass reports whether a product is Ol1n Pass (lifetime or yearly).
func (p Product) IsPass() bool {
	s := strings.ToLower(p.StoreIdentifier)
	return strings.HasPrefix(s, "com.ol1n.pass.") || strings.HasPrefix(s, "pass_")
}

func (c *Client) Products(project string) ([]Product, error) {
	return list[Product](c, "/projects/"+project+"/products")
}

// Day is one day of the revenue chart.
type Day struct {
	Date         time.Time
	Proceeds     float64
	Transactions int
}

// Revenue reads the revenue chart (proceeds, per day) from..to, both inclusive, with optional filters
// (filter name -> RevenueCat ids).
func (c *Client) Revenue(project string, from, to time.Time, filters map[string][]string) ([]Day, error) {
	q := url.Values{
		"resolution": {"0"},
		"start_date": {from.Format("2006-01-02")},
		"end_date":   {to.Format("2006-01-02")},
		"selectors":  {`{"revenue_type":"proceeds"}`},
	}
	if len(filters) > 0 {
		var fs []map[string]any
		for _, name := range sortedKeys(filters) {
			fs = append(fs, map[string]any{"name": name, "values": filters[name]})
		}
		b, _ := json.Marshal(fs)
		q.Set("filters", string(b))
	}
	var r struct {
		Values []json.RawMessage `json:"values"`
	}
	if err := c.get("/projects/"+project+"/charts/revenue", q, &r); err != nil {
		return nil, err
	}
	return parseValues(r.Values)
}

// parseValues reads both shapes the chart answers with: [unix, revenue, transactions] per day, or one
// {cohort, measure, value} object per day and measure (measure 0 = revenue, 1 = transactions).
func parseValues(vals []json.RawMessage) ([]Day, error) {
	byDay := map[int64]*Day{}
	var order []int64
	at := func(ts int64) *Day {
		d, ok := byDay[ts]
		if !ok {
			d = &Day{Date: time.Unix(ts, 0).UTC()}
			byDay[ts] = d
			order = append(order, ts)
		}
		return d
	}
	for _, raw := range vals {
		var arr []float64
		if json.Unmarshal(raw, &arr) == nil {
			if len(arr) < 3 {
				return nil, fmt.Errorf("revenuecat: short chart value %s", raw)
			}
			d := at(int64(arr[0]))
			d.Proceeds += arr[1]
			d.Transactions += int(math.Round(arr[2]))
			continue
		}
		var o struct {
			Cohort  int64   `json:"cohort"`
			Measure int     `json:"measure"`
			Segment *int    `json:"segment"`
			Value   float64 `json:"value"`
		}
		if err := json.Unmarshal(raw, &o); err != nil {
			return nil, fmt.Errorf("revenuecat: chart value %s: %w", raw, err)
		}
		if o.Segment != nil && *o.Segment != 0 {
			// Segment 0 is the total; a segmented answer is not asked for, but never count twice.
			continue
		}
		d := at(o.Cohort)
		switch o.Measure {
		case 0:
			d.Proceeds += o.Value
		case 1:
			d.Transactions += int(math.Round(o.Value))
		}
	}
	out := make([]Day, 0, len(order))
	for _, ts := range order {
		out = append(out, *byDay[ts])
	}
	return out, nil
}

// Any reports whether a chart has any revenue or transaction.
func Any(days []Day) bool {
	for _, d := range days {
		if d.Proceeds != 0 || d.Transactions != 0 {
			return true
		}
	}
	return false
}

// Rows turns one app's charts into rows: pass from the Pass chart, other = all minus Pass.
func Rows(app, store string, all, pass []Day) []db.Row {
	p := map[time.Time]Day{}
	for _, d := range pass {
		p[d.Date] = d
	}
	var rows []db.Row
	add := func(date time.Time, source string, units int, proceeds float64) {
		proceeds = math.Round(proceeds*100) / 100
		if units == 0 && proceeds == 0 {
			return
		}
		rows = append(rows, db.Row{Date: date, Store: "revenuecat", AppID: app, Device: store, Source: source,
			Units: units, Proceeds: proceeds, ProceedsCcy: "USD"})
	}
	for _, d := range all {
		ps := p[d.Date]
		add(d.Date, "pass", ps.Transactions, ps.Proceeds)
		add(d.Date, "other", d.Transactions-ps.Transactions, d.Proceeds-ps.Proceeds)
	}
	return rows
}

func sortedKeys(m map[string][]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	for i := 1; i < len(ks); i++ {
		for j := i; j > 0 && ks[j] < ks[j-1]; j-- {
			ks[j], ks[j-1] = ks[j-1], ks[j]
		}
	}
	return ks
}
