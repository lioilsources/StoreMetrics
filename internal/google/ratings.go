package google

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lioilsources/store-metrics/internal/db"
)

const scopePublisher = "https://www.googleapis.com/auth/androidpublisher"

// ClassifyRatings returns (package, month, byCountry) for a ratings export object
// (stats/ratings/ratings_<pkg>_<YYYYMM>_overview.csv or _country.csv), ok=false for other objects.
func ClassifyRatings(name string) (pkg string, month time.Time, byCountry, ok bool) {
	base := strings.TrimPrefix(name, "stats/ratings/ratings_")
	if base == name {
		return "", time.Time{}, false, false
	}
	switch {
	case strings.HasSuffix(base, "_overview.csv"):
		base = strings.TrimSuffix(base, "_overview.csv")
	case strings.HasSuffix(base, "_country.csv"):
		base, byCountry = strings.TrimSuffix(base, "_country.csv"), true
	default:
		return "", time.Time{}, false, false
	}
	i := strings.LastIndex(base, "_")
	if i < 0 {
		return "", time.Time{}, false, false
	}
	m, err := time.Parse("200601", base[i+1:])
	if err != nil {
		return "", time.Time{}, false, false
	}
	return base[:i], m, byCountry, true
}

// ParseRatings reads a ratings export CSV (Daily Average Rating, Total Average Rating; "NA" when there is none).
// The overview file gives country "".
func ParseRatings(app string, raw []byte) ([]db.Rating, error) {
	r := csv.NewReader(bytes.NewReader(decode(raw)))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	recs, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(recs) < 1 {
		return nil, nil
	}
	col := map[string]int{}
	for i, h := range recs[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	get := func(rec []string, name string) string {
		if i, ok := col[name]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	avg := func(s string) *float64 {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || f <= 0 {
			return nil
		}
		return &f
	}
	var out []db.Rating
	for _, rec := range recs[1:] {
		d, err := time.Parse("2006-01-02", get(rec, "date"))
		if err != nil {
			continue
		}
		row := db.Rating{Date: d, Store: "google", AppID: app, Country: get(rec, "country"),
			Avg: avg(get(rec, "total average rating")), DailyAvg: avg(get(rec, "daily average rating"))}
		if row.Avg == nil && row.DailyAvg == nil {
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

// Reviews returns reviews of pkg from the Play Developer API. Play keeps only the reviews created or edited
// in the last week; the collector stores them, so history grows from the first run. Needs the service account
// permission "Reply to reviews" (read included) in Play Console.
func (c *Client) Reviews(pkg string) ([]byte, error) {
	return c.reviewsPage(pkg, "")
}

func (c *Client) reviewsPage(pkg, page string) ([]byte, error) {
	tok, err := c.tokenFor(scopePublisher)
	if err != nil {
		return nil, err
	}
	q := url.Values{"maxResults": {"100"}}
	if page != "" {
		q.Set("token", page)
	}
	req, _ := http.NewRequest("GET", "https://androidpublisher.googleapis.com/androidpublisher/v3/applications/"+url.PathEscape(pkg)+"/reviews?"+q.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("reviews %s: %d %.300s", pkg, resp.StatusCode, body)
	}
	return body, nil
}

// AllReviews follows the pagination of Reviews (at most 20 pages).
func (c *Client) AllReviews(pkg, app string) ([]db.Review, error) {
	var out []db.Review
	page := ""
	for i := 0; i < 20; i++ {
		body, err := c.reviewsPage(pkg, page)
		if err != nil {
			return out, err
		}
		rs, next, err := ParseReviews(body, app)
		if err != nil {
			return out, err
		}
		out = append(out, rs...)
		if next == "" {
			break
		}
		page = next
	}
	return out, nil
}

type seconds struct {
	Seconds string `json:"seconds"`
}

func (s seconds) time() time.Time {
	n, _ := strconv.ParseInt(s.Seconds, 10, 64)
	return time.Unix(n, 0).UTC()
}

// ParseReviews reads one page of reviews.list. The author name is dropped. A user comment "title\tbody"
// is split into title and body.
func ParseReviews(body []byte, app string) ([]db.Review, string, error) {
	var r struct {
		Reviews []struct {
			ID       string `json:"reviewId"`
			Comments []struct {
				User *struct {
					Text     string  `json:"text"`
					Modified seconds `json:"lastModified"`
					Stars    int     `json:"starRating"`
					Lang     string  `json:"reviewerLanguage"`
					Version  string  `json:"appVersionName"`
				} `json:"userComment"`
				Dev *struct {
					Text     string  `json:"text"`
					Modified seconds `json:"lastModified"`
				} `json:"developerComment"`
			} `json:"comments"`
		} `json:"reviews"`
		Page struct {
			Next string `json:"nextPageToken"`
		} `json:"tokenPagination"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, "", fmt.Errorf("reviews: %w", err)
	}
	var out []db.Review
	for _, rv := range r.Reviews {
		x := db.Review{Store: "google", ID: rv.ID, AppID: app}
		for _, c := range rv.Comments {
			if u := c.User; u != nil {
				x.At, x.Rating, x.Lang, x.AppVersion = u.Modified.time(), u.Stars, u.Lang, u.Version
				x.Body = strings.TrimSpace(u.Text)
				if t, b, ok := strings.Cut(x.Body, "\t"); ok {
					x.Title, x.Body = strings.TrimSpace(t), strings.TrimSpace(b)
				}
			}
			if d := c.Dev; d != nil {
				x.Reply = d.Text
				t := d.Modified.time()
				x.RepliedAt = &t
			}
		}
		if x.ID == "" || x.Rating < 1 || x.Rating > 5 {
			continue
		}
		out = append(out, x)
	}
	return out, r.Page.Next, nil
}
