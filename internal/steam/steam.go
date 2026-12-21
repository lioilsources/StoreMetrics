// Package steam reads daily Steam sales from the Steamworks Partner Financials Web API
// (IPartnerFinancialsService). It needs a Financial Web API key: a Steamworks group with
// "Financial API" access (Users & Permissions > Manage Groups) and a Web API key generated for it.
//
// Flow: GetChangedDatesForPartner(highwatermark) lists the dates whose data changed since the last call
// and returns a new highwatermark; GetDetailedSales(date) returns that day's sales lines in pages
// (repeat with highwatermark_id = max_id until max_id stops changing). The collector replaces each
// changed date whole and stores the new highwatermark only after every date loaded.
//
// Rows go into metrics_daily with store "steam", kind "sales": country = buyer country, device = platform,
// units = net units sold (sold minus returned), downloads = units activated (keys included),
// proceeds = net sales in USD (after returns and tax, before Valve's share).
package steam

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lioilsources/store-metrics/internal/db"
)

// Kind is the metrics_daily kind for Steam sales.
const Kind = "sales"

const defaultBase = "https://partner.steam-api.com"

type Client struct {
	key  string
	base string
	http *http.Client
}

func New(key string) (*Client, error) {
	if key == "" {
		return nil, errors.New("STEAM_FINANCIAL_KEY not set")
	}
	return &Client{key: key, base: defaultBase, http: &http.Client{Timeout: 60 * time.Second}}, nil
}

// WithBase points the client at another host (tests).
func (c *Client) WithBase(base string) *Client { c.base = strings.TrimRight(base, "/"); return c }

func (c *Client) get(method string, q url.Values, out any) error {
	q.Set("key", c.key)
	resp, err := c.http.Get(c.base + "/IPartnerFinancialsService/" + method + "/v001/?" + q.Encode())
	if err != nil {
		// The URL carries the key: never return it in the error.
		return fmt.Errorf("steam %s: request failed", method)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("steam %s: HTTP %d", method, resp.StatusCode)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("steam %s: %w", method, err)
	}
	return nil
}

// ChangedDates returns the dates (YYYY/MM/DD as Steam sends them, normalised to time) changed since hwm
// and the highwatermark to pass next time.
func (c *Client) ChangedDates(hwm string) ([]time.Time, string, error) {
	var r struct {
		Response struct {
			Dates               []string `json:"dates"`
			ResultHighwatermark string   `json:"result_highwatermark"`
		} `json:"response"`
	}
	if err := c.get("GetChangedDatesForPartner", url.Values{"highwatermark": {hwm}}, &r); err != nil {
		return nil, "", err
	}
	var days []time.Time
	for _, s := range r.Response.Dates {
		d, err := parseDate(s)
		if err != nil {
			return nil, "", err
		}
		days = append(days, d)
	}
	return days, r.Response.ResultHighwatermark, nil
}

func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", strings.ReplaceAll(s, "/", "-"))
}

// num accepts a JSON number or a numeric string ("9.69"); Steam sends money as strings.
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*n = num(f)
	return nil
}

// Line is one sales line of GetDetailedSales (only the fields the collector uses).
type Line struct {
	AppID               int64  `json:"appid"`
	PrimaryAppID        int64  `json:"primary_appid"`
	Platform            string `json:"platform"`
	CountryCode         string `json:"country_code"`
	NetUnitsSold        num    `json:"net_units_sold"`
	GrossUnitsActivated num    `json:"gross_units_activated"`
	NetSalesUSD         num    `json:"net_sales_usd"`
}

// DetailedSales returns every sales line of one day, following the max_id paging.
func (c *Client) DetailedSales(day time.Time) ([]Line, error) {
	var all []Line
	id := "0"
	for page := 0; page < 1000; page++ {
		var r struct {
			Response struct {
				Results []Line `json:"results"`
				MaxID   string `json:"max_id"`
			} `json:"response"`
		}
		q := url.Values{"date": {day.Format("2006/01/02")}, "highwatermark_id": {id}}
		if err := c.get("GetDetailedSales", q, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Response.Results...)
		if r.Response.MaxID == "" || r.Response.MaxID == id || len(r.Response.Results) == 0 {
			return all, nil
		}
		id = r.Response.MaxID
	}
	return nil, fmt.Errorf("steam: too many pages for %s", day.Format("2006-01-02"))
}

// Rows sums the lines of one day per app, country and platform. appOf maps a Steam app id to the
// apps.yaml id; lines of unknown apps are skipped and counted.
func Rows(day time.Time, lines []Line, appOf func(int64) string) (rows []db.Row, skipped int) {
	type key struct{ app, country, platform string }
	sum := map[key]*db.Row{}
	var order []key
	for _, l := range lines {
		id := l.PrimaryAppID
		if id == 0 {
			id = l.AppID
		}
		app := appOf(id)
		if app == "" {
			skipped++
			continue
		}
		k := key{app, strings.ToUpper(l.CountryCode), l.Platform}
		r, ok := sum[k]
		if !ok {
			r = &db.Row{Date: day, Store: "steam", AppID: app, Country: k.country, Device: k.platform, ProceedsCcy: "USD"}
			sum[k] = r
			order = append(order, k)
		}
		r.Units += int(l.NetUnitsSold)
		r.Downloads += int(l.GrossUnitsActivated)
		r.Proceeds += float64(l.NetSalesUSD)
	}
	for _, k := range order {
		rows = append(rows, *sum[k])
	}
	return rows, skipped
}
