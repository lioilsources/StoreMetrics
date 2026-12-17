package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lioilsources/store-metrics/internal/db"
	"github.com/lioilsources/store-metrics/internal/google"
	"github.com/lioilsources/store-metrics/internal/search"
)

// gscBackfillDays is how far back the first run of a site reads (Search Console keeps 16 months).
const gscBackfillDays = 480

// runSearch loads Google Search Console and Bing Webmaster data of the sites in GSC_SITES and BING_SITES.
func runSearch(ctx context.Context, d *db.DB) error {
	var errs []error
	if os.Getenv("GSC_SITES") != "" {
		if err := runGSC(ctx, d); err != nil {
			errs = append(errs, fmt.Errorf("google: %w", err))
		}
	}
	if os.Getenv("BING_SITES") != "" {
		if err := runBing(ctx, d); err != nil {
			errs = append(errs, fmt.Errorf("bing: %w", err))
		}
	}
	return errors.Join(errs...)
}

// sitemapURL guesses the sitemap of a property: sc-domain:olin.now → https://olin.now/sitemap.xml.
func sitemapURL(property string) string {
	if dom, ok := strings.CutPrefix(property, "sc-domain:"); ok {
		return "https://" + dom + "/sitemap.xml"
	}
	return strings.TrimSuffix(property, "/") + "/sitemap.xml"
}

func runGSC(ctx context.Context, d *db.DB) error {
	sites, err := search.ParseSites(os.Getenv("GSC_SITES"))
	if err != nil {
		return err
	}
	c, err := google.New(env("GSC_SA_JSON", os.Getenv("GOOGLE_SA_JSON")), "")
	if err != nil {
		return err
	}
	g := &search.GSC{Token: func() (string, error) { return c.Token(search.ScopeGSC) }, HTTP: &http.Client{Timeout: 120 * time.Second}}
	budget, _ := strconv.Atoi(env("GSC_INSPECT_PER_DAY", "200"))
	days, _ := strconv.Atoi(env("GSC_DAYS", "10"))
	today := time.Now().UTC().Truncate(24 * time.Hour)
	to := today.AddDate(0, 0, -1)
	var errs []error
	for _, s := range sites {
		n := days
		if have, _ := d.HaveSearch(ctx, "google", s.App); !have {
			n = gscBackfillDays
		}
		from := today.AddDate(0, 0, -n)
		for _, kind := range []string{"total", "page", "query"} {
			rows, err := g.Analytics(s.Property, kind, from, to)
			if err == nil {
				err = d.ReplaceSearch(ctx, "google", s.App, kind, from, to, rows)
			}
			d.LogRun(ctx, "search_google", kind, &to, err == nil, s.App+errMsg(err), len(rows))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %s: %w", s.App, kind, err))
				break // the same error (access, quota) would repeat for the other kinds
			}
			log.Printf("search google %s %s: %d rows", s.App, kind, len(rows))
		}
		if budget > 0 {
			if err := inspectSite(ctx, d, g, s, budget, today); err != nil {
				errs = append(errs, fmt.Errorf("%s inspection: %w", s.App, err))
			}
		}
	}
	return errors.Join(errs...)
}

// inspectSite syncs the sitemap, inspects up to budget URLs (never inspected or oldest first) and stores
// today's coverage snapshot.
func inspectSite(ctx context.Context, d *db.DB, g *search.GSC, s search.Site, budget int, today time.Time) error {
	sm := env("SEARCH_SITEMAP_"+strings.NewReplacer(".", "_", "-", "_").Replace(strings.ToUpper(s.App)), sitemapURL(s.Property))
	urls, err := search.Sitemap(&http.Client{Timeout: 60 * time.Second}, sm)
	if err != nil {
		return err
	}
	if err := d.SyncSitemap(ctx, "google", s.App, urls); err != nil {
		return err
	}
	todo, err := d.URLsToInspect(ctx, "google", s.App, budget)
	if err != nil {
		return err
	}
	done := 0
	var last error
	for _, u := range todo {
		in, err := g.Inspect(s.Property, u)
		if err != nil {
			last = err
			if strings.Contains(err.Error(), " 429") || strings.Contains(err.Error(), " 403") {
				break // quota or no access: stop for today
			}
			continue
		}
		if err := d.SetInspection(ctx, "google", s.App, u, in.Verdict, in.Coverage, in.LastCrawl); err != nil {
			return err
		}
		done++
	}
	counts, err := d.CoverageCounts(ctx, "google", s.App)
	if err == nil {
		err = d.SetIndex(ctx, today, "google", s.App, counts)
	}
	if err == nil {
		err = last
	}
	d.LogRun(ctx, "search_google", "inspection", &today, err == nil, s.App+errMsg(err), done)
	log.Printf("search google %s: inspected %d of %d sitemap URLs", s.App, done, len(urls))
	return err
}

func runBing(ctx context.Context, d *db.DB) error {
	sites, err := search.ParseSites(os.Getenv("BING_SITES"))
	if err != nil {
		return err
	}
	b := &search.Bing{Key: os.Getenv("BING_API_KEY"), HTTP: &http.Client{Timeout: 60 * time.Second}}
	var errs []error
	for _, s := range sites {
		for _, kind := range []string{"total", "page", "query"} {
			rows, err := b.Stats(s.Property, kind)
			var to time.Time
			if err == nil && len(rows) > 0 {
				from := rows[0].Date
				to = from
				for _, r := range rows {
					if r.Date.Before(from) {
						from = r.Date
					}
					if r.Date.After(to) {
						to = r.Date
					}
				}
				err = d.ReplaceSearch(ctx, "bing", s.App, kind, from, to, rows)
			}
			d.LogRun(ctx, "search_bing", kind, nil, err == nil, s.App+errMsg(err), len(rows))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %s: %w", s.App, kind, err))
				break
			}
			log.Printf("search bing %s %s: %d rows", s.App, kind, len(rows))
		}
		day, counts, err := b.Crawl(s.Property)
		if err == nil {
			err = d.SetIndex(ctx, day, "bing", s.App, counts)
		}
		d.LogRun(ctx, "search_bing", "crawl", nil, err == nil, s.App+errMsg(err), len(counts))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s crawl: %w", s.App, err))
		}
	}
	return errors.Join(errs...)
}
