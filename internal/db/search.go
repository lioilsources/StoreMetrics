package db

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// SearchRow is one line of search_daily.
type SearchRow struct {
	Date        time.Time
	Query       string
	Page        string
	Country     string
	Device      string
	Clicks      int
	Impressions int
	Position    *float64
}

// ReplaceSearch deletes search_daily rows of (engine, site, kind) between from and to (inclusive) and inserts rows.
// Rows sharing a key are merged (clicks and impressions summed, position impression-weighted).
func (d *DB) ReplaceSearch(ctx context.Context, engine, site, kind string, from, to time.Time, rows []SearchRow) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM search_daily WHERE engine=$1 AND site=$2 AND kind=$3 AND date BETWEEN $4 AND $5`,
		engine, site, kind, from, to); err != nil {
		return err
	}
	b := &pgx.Batch{}
	for _, r := range rows {
		b.Queue(`INSERT INTO search_daily (date,engine,site,kind,query,page,country,device,clicks,impressions,position)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
ON CONFLICT (date,engine,site,kind,query,page,country,device) DO UPDATE SET
 position = CASE WHEN search_daily.impressions+EXCLUDED.impressions > 0 AND search_daily.position IS NOT NULL AND EXCLUDED.position IS NOT NULL
   THEN (search_daily.position*search_daily.impressions + EXCLUDED.position*EXCLUDED.impressions)/(search_daily.impressions+EXCLUDED.impressions)
   ELSE COALESCE(EXCLUDED.position, search_daily.position) END,
 clicks = search_daily.clicks+EXCLUDED.clicks, impressions = search_daily.impressions+EXCLUDED.impressions`,
			r.Date, engine, site, kind, r.Query, r.Page, r.Country, r.Device, r.Clicks, r.Impressions, r.Position)
	}
	if err := tx.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetIndex replaces the index snapshot of (date, engine, site) with counts per state.
func (d *DB) SetIndex(ctx context.Context, day time.Time, engine, site string, counts map[string]int) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM search_index WHERE date=$1 AND engine=$2 AND site=$3`, day, engine, site); err != nil {
		return err
	}
	for state, n := range counts {
		if _, err := tx.Exec(ctx, `INSERT INTO search_index (date,engine,site,state,pages) VALUES ($1,$2,$3,$4,$5)`, day, engine, site, state, n); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// SyncSitemap records the sitemap URLs of a site: new ones are added, URLs gone from the sitemap are flagged.
func (d *DB) SyncSitemap(ctx context.Context, engine, site string, urls []string) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE search_urls SET in_sitemap = (url = ANY($3)) WHERE engine=$1 AND site=$2`, engine, site, urls); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO search_urls (engine,site,url) SELECT $1,$2,u FROM unnest($3::text[]) u ON CONFLICT DO NOTHING`, engine, site, urls); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// URLsToInspect returns up to n sitemap URLs, never inspected first, then the longest ago.
func (d *DB) URLsToInspect(ctx context.Context, engine, site string, n int) ([]string, error) {
	rows, err := d.Pool.Query(ctx, `SELECT url FROM search_urls WHERE engine=$1 AND site=$2 AND in_sitemap
ORDER BY inspected_at NULLS FIRST, url LIMIT $3`, engine, site, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SetInspection stores the latest inspection result of one URL.
func (d *DB) SetInspection(ctx context.Context, engine, site, url, verdict, coverage string, lastCrawl *time.Time) error {
	_, err := d.Pool.Exec(ctx, `UPDATE search_urls SET verdict=$4, coverage_state=$5, last_crawl=$6, inspected_at=now()
WHERE engine=$1 AND site=$2 AND url=$3`, engine, site, url, verdict, coverage, lastCrawl)
	return err
}

// CoverageCounts counts sitemap URLs per latest coverage state ("" = not inspected yet → "not_inspected").
func (d *DB) CoverageCounts(ctx context.Context, engine, site string) (map[string]int, error) {
	rows, err := d.Pool.Query(ctx, `SELECT COALESCE(NULLIF(coverage_state,''),'not_inspected'), count(*) FROM search_urls
WHERE engine=$1 AND site=$2 AND in_sitemap GROUP BY 1`, engine, site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		m[s] = n
	}
	return m, rows.Err()
}

// HaveSearch reports whether any search_daily row exists for (engine, site).
func (d *DB) HaveSearch(ctx context.Context, engine, site string) (bool, error) {
	var ok bool
	err := d.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM search_daily WHERE engine=$1 AND site=$2)`, engine, site).Scan(&ok)
	return ok, err
}

// MergeIndex writes counts per state into the index snapshot of (date, engine, site) and keeps its other states.
func (d *DB) MergeIndex(ctx context.Context, day time.Time, engine, site string, counts map[string]int) error {
	b := &pgx.Batch{}
	for state, n := range counts {
		b.Queue(`INSERT INTO search_index (date,engine,site,state,pages) VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (date,engine,site,state) DO UPDATE SET pages=EXCLUDED.pages`, day, engine, site, state, n)
	}
	return d.Pool.SendBatch(ctx, b).Close()
}

// HaveIndexState reports whether search_index has any row of (engine, site, state).
func (d *DB) HaveIndexState(ctx context.Context, engine, site, state string) (bool, error) {
	var ok bool
	err := d.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM search_index WHERE engine=$1 AND site=$2 AND state=$3)`, engine, site, state).Scan(&ok)
	return ok, err
}

// ReplaceURLSamples replaces the search_urls rows of (engine, site) with sample URLs of one state. Only for
// engines that return samples instead of a result per sitemap URL.
func (d *DB) ReplaceURLSamples(ctx context.Context, engine, site, verdict, state string, urls []string) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM search_urls WHERE engine=$1 AND site=$2`, engine, site); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO search_urls (engine,site,url,verdict,coverage_state,inspected_at,in_sitemap)
SELECT $1,$2,u,$3,$4,now(),false FROM unnest($5::text[]) u ON CONFLICT DO NOTHING`, engine, site, verdict, state, urls); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
