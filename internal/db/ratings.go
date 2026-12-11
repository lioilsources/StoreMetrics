package db

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Rating is one line of ratings_daily. Nil pointers are stored as NULL (the source has no such number).
type Rating struct {
	Date     time.Time
	Store    string
	AppID    string
	Country  string
	Avg      *float64
	Count    *int
	DailyAvg *float64
}

// Review is one store review. The reviewer's name is never stored.
type Review struct {
	Store, ID, AppID string
	At               time.Time
	Rating           int
	Title, Body      string
	Territory, Lang  string
	AppVersion       string
	Reply            string
	RepliedAt        *time.Time
}

// ReplaceRatings deletes ratings of store for apps between from and to (inclusive) and inserts rows, in one transaction.
func (d *DB) ReplaceRatings(ctx context.Context, store string, from, to time.Time, apps []string, rows []Rating) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM ratings_daily WHERE store=$1 AND date BETWEEN $2 AND $3 AND app_id = ANY($4)`,
		store, from, to, apps); err != nil {
		return err
	}
	b := &pgx.Batch{}
	for _, r := range rows {
		b.Queue(`INSERT INTO ratings_daily (date, store, app_id, country, avg_rating, rating_count, daily_avg) VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (date, store, app_id, country) DO UPDATE SET avg_rating = EXCLUDED.avg_rating, rating_count = EXCLUDED.rating_count, daily_avg = EXCLUDED.daily_avg`,
			r.Date, store, r.AppID, r.Country, r.Avg, r.Count, r.DailyAvg)
	}
	if err := tx.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpsertReviews inserts new reviews and updates edited ones (text, rating, reply). Returns how many were new.
func (d *DB) UpsertReviews(ctx context.Context, rows []Review) (int, error) {
	b := &pgx.Batch{}
	for _, r := range rows {
		b.Queue(`INSERT INTO reviews (store, review_id, app_id, at, rating, title, body, territory, lang, app_version, reply, replied_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
ON CONFLICT (store, review_id) DO UPDATE SET at = EXCLUDED.at, rating = EXCLUDED.rating, title = EXCLUDED.title, body = EXCLUDED.body,
  app_version = EXCLUDED.app_version, reply = EXCLUDED.reply, replied_at = EXCLUDED.replied_at
RETURNING (xmax = 0)`,
			r.Store, r.ID, r.AppID, r.At, r.Rating, r.Title, r.Body, r.Territory, r.Lang, r.AppVersion, r.Reply, r.RepliedAt)
	}
	res := d.Pool.SendBatch(ctx, b)
	defer res.Close()
	fresh := 0
	for range rows {
		var inserted bool
		if err := res.QueryRow().Scan(&inserted); err != nil {
			return fresh, err
		}
		if inserted {
			fresh++
		}
	}
	return fresh, res.Close()
}
