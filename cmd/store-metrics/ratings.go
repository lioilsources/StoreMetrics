package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/lioilsources/store-metrics/internal/apple"
	"github.com/lioilsources/store-metrics/internal/db"
	"github.com/lioilsources/store-metrics/internal/google"
	"github.com/lioilsources/store-metrics/internal/telemetry"
)

// ratingCountries are the App Store storefronts whose rating is snapshotted daily (RATINGS_COUNTRIES).
func ratingCountries() []string {
	var out []string
	for _, c := range strings.Split(env("RATINGS_COUNTRIES", "cz,sk,us,gb,de"), ",") {
		if c = strings.ToLower(strings.TrimSpace(c)); len(c) == 2 {
			out = append(out, c)
		}
	}
	return out
}

// runRatings loads ratings and reviews (LIVEOPS phase 1):
//   - App Store rating per storefront from the public lookup API, every run (no key);
//   - Play ratings from the ratings export in the bulk-report bucket (same access as installs);
//   - App Store reviews only with APPLE_REVIEWS_KEY_ID/APPLE_REVIEWS_KEY_PATH (a key that may read reviews);
//   - Play reviews only with PLAY_REVIEWS=1 (service account with "Reply to reviews").
func runRatings(ctx context.Context, d *db.DB, apps []App) error {
	var errs []error
	today := time.Now().UTC().Truncate(24 * time.Hour)
	ids := map[string]int64{}
	if err := appleRatings(ctx, d, apps, today, ids); err != nil {
		errs = append(errs, err)
	}
	if os.Getenv("APPLE_REVIEWS_KEY_ID") != "" {
		if err := appleReviews(ctx, d, apps, ids); err != nil {
			errs = append(errs, err)
		}
	}
	if os.Getenv("GOOGLE_SA_JSON") != "" {
		c, err := google.New(os.Getenv("GOOGLE_SA_JSON"), os.Getenv("GCS_BUCKET"))
		if err != nil {
			errs = append(errs, err)
		} else {
			if err := googleRatings(ctx, d, c, apps); err != nil {
				errs = append(errs, err)
			}
			if os.Getenv("PLAY_REVIEWS") == "1" {
				if err := googleReviews(ctx, d, c, apps); err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

// appleRatings snapshots today's rating of every app in every storefront. ids gets the App Store id of each app found.
func appleRatings(ctx context.Context, d *db.DB, apps []App, today time.Time, ids map[string]int64) error {
	p := apple.NewPublic()
	countries := ratingCountries()
	var rows []db.Rating
	var loaded []string
	var errs []error
	for _, a := range apps {
		bundles := apple.BundleIDs(a.AppleSKUs)
		if len(bundles) == 0 {
			continue
		}
		var id int64
		for _, b := range bundles {
			for _, c := range countries {
				l, ok, err := p.ByBundle(b, c)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", a.ID, err))
					continue
				}
				if ok {
					id = l.TrackID
					break
				}
			}
			if id != 0 {
				break
			}
		}
		if id == 0 {
			continue // not on sale in these storefronts
		}
		ids[a.ID] = id
		loaded = append(loaded, a.ID)
		for _, c := range countries {
			l, ok, err := p.ByID(id, c)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %s: %w", a.ID, c, err))
				continue
			}
			if !ok {
				continue
			}
			r := db.Rating{Date: today, Store: "apple", AppID: a.ID, Country: strings.ToUpper(c), Count: &l.Count}
			if l.Count > 0 {
				avg := l.Avg
				r.Avg = &avg
			}
			rows = append(rows, r)
		}
	}
	var err error
	if len(loaded) > 0 {
		err = d.ReplaceRatings(ctx, "apple", today, today, loaded, rows)
	}
	d.LogRun(ctx, "apple", "ratings", &today, err == nil && len(errs) == 0, errMsg(errors.Join(append(errs, err)...)), len(rows))
	log.Printf("apple: ratings of %d apps, %d storefront rows", len(loaded), len(rows))
	return errors.Join(append(errs, err)...)
}

func appleReviews(ctx context.Context, d *db.DB, apps []App, ids map[string]int64) error {
	c, err := apple.New(os.Getenv("APPLE_REVIEWS_KEY_ID"), os.Getenv("ASC_ISSUER_ID"), os.Getenv("APPLE_REVIEWS_KEY_PATH"), "")
	if err != nil {
		return fmt.Errorf("apple reviews key: %w", err)
	}
	var errs []error
	fresh, total := 0, 0
	for _, a := range apps {
		id, ok := ids[a.ID]
		if !ok {
			continue
		}
		body, err := c.CustomerReviews(id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		rs, err := apple.ParseCustomerReviews(body, a.ID)
		if err == nil {
			var n int
			n, err = d.UpsertReviews(ctx, rs)
			fresh += n
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.ID, err))
			continue
		}
		total += len(rs)
	}
	err = errors.Join(errs...)
	d.LogRun(ctx, "apple", "reviews", nil, err == nil, errMsg(err), fresh)
	log.Printf("apple: %d reviews seen, %d new", total, fresh)
	return err
}

// googleRatings loads the ratings export: the first run everything, later the last two months.
func googleRatings(ctx context.Context, d *db.DB, c *google.Client, apps []App) error {
	pkgToApp := map[string]string{}
	for _, a := range apps {
		if a.PlayPackage != "" {
			pkgToApp[strings.ToLower(a.PlayPackage)] = a.ID
		}
	}
	var everOK bool
	_ = d.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM collector_runs WHERE store='google' AND kind='ratings' AND ok)`).Scan(&everOK)
	cutoff := time.Time{}
	if everOK {
		n := time.Now().UTC()
		cutoff = time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	}
	objs, err := c.List("stats/ratings/")
	if err != nil {
		d.LogRun(ctx, "google", "ratings", nil, false, err.Error(), 0)
		return err
	}
	// The overview and the country file of one month are replaced together.
	type key struct {
		app   string
		month time.Time
	}
	batches := map[key][]db.Rating{}
	var errs []error
	for _, o := range objs {
		pkg, month, _, ok := google.ClassifyRatings(o.Name)
		app := pkgToApp[strings.ToLower(pkg)]
		if !ok || app == "" || month.Before(cutoff) {
			continue
		}
		body, err := c.Download(o.Name)
		if err == nil {
			var rows []db.Rating
			rows, err = google.ParseRatings(app, body)
			k := key{app, month}
			batches[k] = append(batches[k], rows...)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", o.Name, err))
		}
	}
	n := 0
	for k, rows := range batches {
		if err := d.ReplaceRatings(ctx, "google", k.month, k.month.AddDate(0, 1, -1), []string{k.app}, rows); err != nil {
			errs = append(errs, fmt.Errorf("%s %s: %w", k.app, k.month.Format("2006-01"), err))
			continue
		}
		n += len(rows)
	}
	err = errors.Join(errs...)
	d.LogRun(ctx, "google", "ratings", nil, err == nil, errMsg(err), n)
	log.Printf("google: ratings %d rows from %d app-months", n, len(batches))
	return err
}

func googleReviews(ctx context.Context, d *db.DB, c *google.Client, apps []App) error {
	var errs []error
	fresh, total := 0, 0
	for _, a := range apps {
		if a.PlayPackage == "" {
			continue
		}
		rs, err := c.AllReviews(a.PlayPackage, a.ID)
		if err == nil {
			var n int
			n, err = d.UpsertReviews(ctx, rs)
			fresh += n
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.ID, err))
			continue
		}
		total += len(rs)
	}
	err := errors.Join(errs...)
	d.LogRun(ctx, "google", "reviews", nil, err == nil, errMsg(err), fresh)
	log.Printf("google: %d reviews seen, %d new", total, fresh)
	return err
}

// ratingsReport answers "how are the apps rated and what do people write" from ratings_daily and reviews.
func ratingsReport(ctx context.Context, q telemetry.Querier, w io.Writer, since, now time.Time) error {
	fmt.Fprintf(w, "# Hodnocení a recenze\n\nRecenze od %s (UTC). Apple: hodnocení podle obchodu (všechny verze), Google: celkový průměr z exportu.\n\n",
		since.UTC().Format("2006-01-02"))
	for _, t := range []struct{ title, sql string }{
		{"Poslední hodnocení", `SELECT DISTINCT ON (app_id, store, country) app_id AS appka, store AS obchod, CASE WHEN country = '' THEN 'vše' ELSE country END AS "země",
  date::text AS den, avg_rating AS "průměr", rating_count AS "počet"
FROM ratings_daily WHERE date >= $1::date - 45 ORDER BY app_id, store, country, date DESC`},
		{"Recenze", `SELECT at::date::text AS den, app_id AS appka, store AS obchod, rating AS "★", coalesce(nullif(territory, ''), lang) AS "kde",
  left(regexp_replace(trim(title || ' ' || body), '\s+', ' ', 'g'), 160) AS text, app_version AS verze,
  CASE WHEN reply <> '' THEN 'ano' ELSE '' END AS "odpověď"
FROM reviews WHERE at >= $1 ORDER BY at DESC LIMIT 100`},
	} {
		cols, rows, err := q.Query(ctx, t.sql, since)
		if err != nil {
			return fmt.Errorf("%s: %w", t.title, err)
		}
		fmt.Fprintf(w, "## %s\n\n", t.title)
		telemetry.Markdown(w, cols, rows)
		fmt.Fprintln(w)
	}
	return nil
}
