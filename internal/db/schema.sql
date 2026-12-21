-- store-metrics schema (ANALYTICS_PLAN.md §4). Idempotent: runs at every collector start.
CREATE TABLE IF NOT EXISTS metrics_daily (
  date            date        NOT NULL,
  store           text        NOT NULL,             -- apple | google | web | steam
  kind            text        NOT NULL,             -- report family: sales | installs | store_performance | traffic | earnings
  app_id          text        NOT NULL,             -- internal id from apps.yaml
  country         text        NOT NULL DEFAULT '',  -- ISO 3166 alpha-2
  device          text        NOT NULL DEFAULT '',
  source          text        NOT NULL DEFAULT '',  -- search | browse | web | app_referrer | qr | campaign | other
  campaign        text        NOT NULL DEFAULT '',
  downloads       integer     NOT NULL DEFAULT 0,   -- first-time downloads / new user installs
  redownloads     integer     NOT NULL DEFAULT 0,
  updates         integer     NOT NULL DEFAULT 0,
  uninstalls      integer     NOT NULL DEFAULT 0,
  active_devices  integer     NOT NULL DEFAULT 0,
  impressions     integer     NOT NULL DEFAULT 0,
  page_views      integer     NOT NULL DEFAULT 0,   -- product page / store listing visitors
  units           integer     NOT NULL DEFAULT 0,   -- paid units (IAP, sales)
  proceeds        numeric(14,4) NOT NULL DEFAULT 0, -- developer proceeds in proceeds_ccy
  proceeds_ccy    text        NOT NULL DEFAULT '',
  PRIMARY KEY (date, store, kind, app_id, country, device, source, campaign, proceeds_ccy)
);
CREATE INDEX IF NOT EXISTS metrics_daily_app_date ON metrics_daily (app_id, date);

CREATE TABLE IF NOT EXISTS collector_runs (
  id       bigserial PRIMARY KEY,
  at       timestamptz NOT NULL DEFAULT now(),
  store    text NOT NULL,
  kind     text NOT NULL,
  day      date,
  ok       boolean NOT NULL,
  message  text NOT NULL DEFAULT '',
  rows     integer NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS collector_runs_lookup ON collector_runs (store, kind, day) WHERE ok;

-- QR attribution (§5); filled later by the olin.now/q shortlink and first-open pings.
CREATE TABLE IF NOT EXISTS qr_scans   (date date NOT NULL, campaign text NOT NULL, os text NOT NULL DEFAULT '', country text NOT NULL DEFAULT '', scans integer NOT NULL DEFAULT 0, PRIMARY KEY (date, campaign, os, country));
CREATE TABLE IF NOT EXISTS first_open (date date NOT NULL, app_id text NOT NULL, platform text NOT NULL, campaign text NOT NULL DEFAULT '', count integer NOT NULL DEFAULT 0, PRIMARY KEY (date, app_id, platform, campaign));
CREATE TABLE IF NOT EXISTS qr_placements (place text PRIMARY KEY, placed_on date, print_cost_czk numeric(10,2));

-- Ratings and reviews (LIVEOPS plan, phase 1). ratings_daily: one snapshot per collector day.
-- Apple: public lookup per storefront (avg_rating, rating_count, all versions). Google: Play ratings export
-- (avg_rating = total average, daily_avg = average of that day's ratings; no counts), country '' = overview.
CREATE TABLE IF NOT EXISTS ratings_daily (
  date          date         NOT NULL,
  store         text         NOT NULL,
  app_id        text         NOT NULL,
  country       text         NOT NULL DEFAULT '',
  avg_rating    numeric(4,3),
  rating_count  integer,
  daily_avg     numeric(4,3),
  PRIMARY KEY (date, store, app_id, country)
);
-- Reviews with text. No reviewer name or id is stored. territory: Apple ISO 3166 alpha-3; lang: Play reviewer language.
CREATE TABLE IF NOT EXISTS reviews (
  store        text        NOT NULL,
  review_id    text        NOT NULL,
  app_id       text        NOT NULL,
  at           timestamptz NOT NULL,
  rating       smallint    NOT NULL,
  title        text        NOT NULL DEFAULT '',
  body         text        NOT NULL DEFAULT '',
  territory    text        NOT NULL DEFAULT '',
  lang         text        NOT NULL DEFAULT '',
  app_version  text        NOT NULL DEFAULT '',
  reply        text        NOT NULL DEFAULT '',
  replied_at   timestamptz,
  first_seen   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (store, review_id)
);
CREATE INDEX IF NOT EXISTS reviews_app_at ON reviews (app_id, at);

-- Search engines (Google Search Console, Bing Webmaster). site = app id of the website from CF_SITES (olin.now).
-- kind: total (per day), page (day x page), country (day x country), device (day x device), all incl. anonymized
-- queries, and query (day x query x page x country x device; Google drops anonymized queries here, so it sums lower).
-- page may sum higher than total: one search showing two of our pages counts once in total, once per page here.
-- Never sum across kinds. Bing has total, page and query only.
-- Bing query/page rows are weekly buckets: date = bucket date as Bing reports it. position = average position
-- (1 = top), weight by impressions when aggregating.
CREATE TABLE IF NOT EXISTS search_daily (
  date         date          NOT NULL,
  engine       text          NOT NULL,             -- google | bing
  site         text          NOT NULL,
  kind         text          NOT NULL,             -- total | page | country | device | query
  query        text          NOT NULL DEFAULT '',
  page         text          NOT NULL DEFAULT '',
  country      text          NOT NULL DEFAULT '',  -- Google: ISO 3166 alpha-3 lowercase as GSC returns it
  device       text          NOT NULL DEFAULT '',  -- DESKTOP | MOBILE | TABLET
  clicks       integer       NOT NULL DEFAULT 0,
  impressions  integer       NOT NULL DEFAULT 0,
  position     numeric(8,2),
  PRIMARY KEY (date, engine, site, kind, query, page, country, device)
);
CREATE INDEX IF NOT EXISTS search_daily_site_date ON search_daily (site, engine, kind, date);

-- Index coverage snapshot per day: state = coverage state (Google URL Inspection, latest result per URL) or
-- a Bing crawl counter (in_index, crawled, crawl_errors, blocked_by_robots). Seznam: content, redirect, index, error
-- from the daily snapshot; indexed (= index), downloaded (= doc_count), content, redirected, error from
-- Seznam's own history, which skips days and lags about 3 days. Never sum states.
CREATE TABLE IF NOT EXISTS search_index (
  date    date    NOT NULL,
  engine  text    NOT NULL,
  site    text    NOT NULL,
  state   text    NOT NULL,
  pages   integer NOT NULL DEFAULT 0,
  PRIMARY KEY (date, engine, site, state)
);

-- Latest Google URL Inspection result per sitemap URL (rotated, a daily budget of inspections per site).
-- Seznam: only the sample of URLs with an error it returned last (verdict FAIL, coverage_state error, in_sitemap false).
CREATE TABLE IF NOT EXISTS search_urls (
  engine          text        NOT NULL,
  site            text        NOT NULL,
  url             text        NOT NULL,
  verdict         text        NOT NULL DEFAULT '',  -- PASS | NEUTRAL | FAIL | '' (not inspected yet)
  coverage_state  text        NOT NULL DEFAULT '',  -- e.g. "Submitted and indexed", "Crawled - currently not indexed"
  last_crawl      timestamptz,
  inspected_at    timestamptz,
  in_sitemap      boolean     NOT NULL DEFAULT true,
  PRIMARY KEY (engine, site, url)
);

-- Cursor of incremental sources (Steam financial API highwatermark). Deleting a row reloads that source in full.
CREATE TABLE IF NOT EXISTS source_state (
  source  text        PRIMARY KEY,
  value   text        NOT NULL,
  at      timestamptz NOT NULL DEFAULT now()
);
