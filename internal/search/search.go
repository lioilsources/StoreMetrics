// Package search reads search-engine metrics of our websites: Google Search Console (search analytics and
// URL Inspection) and Bing Webmaster Tools. Rows go into search_daily, search_index and search_urls.
//
// Seznam Webmaster has an API too, but its documentation is only inside the logged-in tool and, per the public
// help, it covers crawling and indexing (pages in the index, errors), not queries or clicks. Not collected yet.
package search

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Site maps an app id from CF_SITES (e.g. olin.now) to the property id the engine uses.
type Site struct {
	App      string // site column, same as the web app id in metrics_daily
	Property string // GSC: sc-domain:olin.now or https://olin.now/ ; Bing: https://olin.now/
}

// ParseSites parses "app=property,app=property". Property may contain ':' and '/'.
func ParseSites(s string) ([]Site, error) {
	var out []Site
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		app, prop, ok := strings.Cut(part, "=")
		if !ok || app == "" || prop == "" {
			return nil, fmt.Errorf("bad site %q, want app=property", part)
		}
		out = append(out, Site{App: strings.TrimSpace(app), Property: strings.TrimSpace(prop)})
	}
	return out, nil
}

type sitemapDoc struct {
	XMLName xml.Name
	URLs    []struct {
		Loc string `xml:"loc"`
	} `xml:"url"`
	Sitemaps []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

// ParseSitemap returns page URLs and child sitemap URLs of a sitemap or sitemap index.
func ParseSitemap(b []byte) (pages, children []string, err error) {
	var d sitemapDoc
	if err := xml.Unmarshal(b, &d); err != nil {
		return nil, nil, err
	}
	for _, u := range d.URLs {
		if l := strings.TrimSpace(u.Loc); l != "" {
			pages = append(pages, l)
		}
	}
	for _, s := range d.Sitemaps {
		if l := strings.TrimSpace(s.Loc); l != "" {
			children = append(children, l)
		}
	}
	return pages, children, nil
}

// Sitemap downloads a sitemap (following one level of sitemap index) and returns all page URLs.
func Sitemap(c *http.Client, url string) ([]string, error) {
	var all []string
	queue, seen := []string{url}, map[string]bool{}
	for depth := 0; depth < 3 && len(queue) > 0; depth++ {
		var next []string
		for _, u := range queue {
			if seen[u] {
				continue
			}
			seen[u] = true
			resp, err := c.Get(u)
			if err != nil {
				return nil, err
			}
			b, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
			resp.Body.Close()
			if err != nil {
				return nil, err
			}
			if resp.StatusCode != 200 {
				return nil, fmt.Errorf("sitemap %s: HTTP %d", u, resp.StatusCode)
			}
			p, ch, err := ParseSitemap(b)
			if err != nil {
				return nil, fmt.Errorf("sitemap %s: %w", u, err)
			}
			all = append(all, p...)
			next = append(next, ch...)
		}
		queue = next
	}
	if len(all) == 0 {
		return nil, errors.New("sitemap has no URLs: " + url)
	}
	return all, nil
}
