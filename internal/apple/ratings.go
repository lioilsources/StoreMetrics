package apple

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lioilsources/store-metrics/internal/db"
)

// Public reads the public iTunes lookup API (no key): app id by bundle id and the rating of a storefront.
type Public struct {
	HTTP *http.Client
	Base string        // https://itunes.apple.com
	Gap  time.Duration // pause before every call after the first: the API allows about 20 calls a minute
	last time.Time
}

func NewPublic() *Public {
	return &Public{HTTP: &http.Client{Timeout: 30 * time.Second}, Base: "https://itunes.apple.com", Gap: 3 * time.Second}
}

// Lookup is one storefront's view of an app.
type Lookup struct {
	TrackID int64
	Avg     float64
	Count   int
}

// ParseLookup reads the first result of a lookup response; ok is false when there is none
// (the app is not sold in that storefront or the bundle id is wrong).
func ParseLookup(body []byte) (Lookup, bool, error) {
	var r struct {
		Results []struct {
			TrackID int64   `json:"trackId"`
			Avg     float64 `json:"averageUserRating"`
			Count   int     `json:"userRatingCount"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return Lookup{}, false, fmt.Errorf("lookup: %w", err)
	}
	if len(r.Results) == 0 || r.Results[0].TrackID == 0 {
		return Lookup{}, false, nil
	}
	x := r.Results[0]
	return Lookup{TrackID: x.TrackID, Avg: x.Avg, Count: x.Count}, true, nil
}

// ByBundle looks the app up by bundle id in storefront country (alpha-2, lower case).
func (p *Public) ByBundle(bundle, country string) (Lookup, bool, error) {
	return p.lookup(url.Values{"bundleId": {bundle}, "country": {country}})
}

// ByID looks the app up by its App Store id in storefront country.
func (p *Public) ByID(id int64, country string) (Lookup, bool, error) {
	return p.lookup(url.Values{"id": {fmt.Sprint(id)}, "country": {country}})
}

func (p *Public) lookup(q url.Values) (Lookup, bool, error) {
	if wait := p.Gap - time.Since(p.last); p.Gap > 0 && !p.last.IsZero() && wait > 0 {
		time.Sleep(wait)
	}
	p.last = time.Now()
	resp, err := p.HTTP.Get(p.Base + "/lookup?" + q.Encode())
	if err != nil {
		return Lookup{}, false, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return Lookup{}, false, fmt.Errorf("lookup %s: %d %s", q.Encode(), resp.StatusCode, truncate(body, 200))
	}
	return ParseLookup(body)
}

// BundleIDs are the entries of apple_skus that look like a bundle id (custom SKUs have no dot).
func BundleIDs(skus []string) []string {
	var out []string
	for _, s := range skus {
		if strings.Contains(s, ".") {
			out = append(out, s)
		}
	}
	return out
}

// CustomerReviews returns the newest reviews (up to 200) of App Store app id with the developer's response.
// Needs an API key whose role may read reviews (Admin, App Manager or Customer Support); the Finance key
// of the Sales reports gets 403.
func (c *Client) CustomerReviews(appStoreID int64) ([]byte, error) {
	q := url.Values{}
	q.Set("sort", "-createdDate")
	q.Set("limit", "200")
	q.Set("include", "response")
	q.Set("fields[customerReviews]", "rating,title,body,createdDate,territory,response")
	q.Set("fields[customerReviewResponses]", "responseBody,lastModifiedDate")
	tok, err := c.token()
	if err != nil {
		return nil, err
	}
	req, _ := http.NewRequest("GET", fmt.Sprintf("https://api.appstoreconnect.apple.com/v1/apps/%d/customerReviews?%s", appStoreID, q.Encode()), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("customerReviews %d: %d %s", appStoreID, resp.StatusCode, truncate(body, 300))
	}
	return body, nil
}

// ParseCustomerReviews turns a customerReviews response into reviews of app. The nickname is dropped.
func ParseCustomerReviews(body []byte, app string) ([]db.Review, error) {
	var r struct {
		Data []struct {
			ID         string `json:"id"`
			Attributes struct {
				Rating    int       `json:"rating"`
				Title     string    `json:"title"`
				Body      string    `json:"body"`
				Created   time.Time `json:"createdDate"`
				Territory string    `json:"territory"`
			} `json:"attributes"`
			Relationships struct {
				Response struct {
					Data *struct {
						ID string `json:"id"`
					} `json:"data"`
				} `json:"response"`
			} `json:"relationships"`
		} `json:"data"`
		Included []struct {
			Type       string `json:"type"`
			ID         string `json:"id"`
			Attributes struct {
				Body     string    `json:"responseBody"`
				Modified time.Time `json:"lastModifiedDate"`
			} `json:"attributes"`
		} `json:"included"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("customerReviews: %w", err)
	}
	type reply struct {
		body string
		at   time.Time
	}
	replies := map[string]reply{}
	for _, in := range r.Included {
		if in.Type == "customerReviewResponses" {
			replies[in.ID] = reply{in.Attributes.Body, in.Attributes.Modified}
		}
	}
	var out []db.Review
	for _, d := range r.Data {
		a := d.Attributes
		if d.ID == "" || a.Rating < 1 || a.Rating > 5 {
			continue
		}
		rv := db.Review{Store: "apple", ID: d.ID, AppID: app, At: a.Created.UTC(), Rating: a.Rating,
			Title: a.Title, Body: a.Body, Territory: a.Territory}
		if ref := d.Relationships.Response.Data; ref != nil {
			if rp, ok := replies[ref.ID]; ok {
				rv.Reply = rp.body
				t := rp.at.UTC()
				rv.RepliedAt = &t
			}
		}
		out = append(out, rv)
	}
	return out, nil
}
