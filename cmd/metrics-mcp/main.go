// metrics-mcp: read-only MCP server (Streamable HTTP, stateless JSON) over the store-metrics database.
//
// It is the connector behind the App Metrics dashboard on claude.ai: the dashboard calls its tools
// live, so the page always shows what the collector last loaded, with no file uploads in between.
// Runs as the `mcp` service in deploy/docker-compose.yml behind Caddy and the Cloudflare tunnel;
// Cloudflare Access in front of the hostname does the sign-in (OAuth), this server has no auth of its own.
//
// Only fixed SELECT queries run, on a read-only transaction; a client never sends SQL.
//
//	metrics-mcp              serve (env: DATABASE_URL, LISTEN)
//	metrics-mcp healthcheck  exit 0 when the local /healthz answers 200
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const protocolVersion = "2025-06-18"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	addr := os.Getenv("LISTEN")
	if addr == "" {
		addr = ":8080"
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(addr))
	}
	if err := run(logger, addr); err != nil {
		logger.Error("metrics-mcp stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, addr string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	// Every session is read-only, whatever the role may do.
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	s := &server{q: pgQuerier{pool}, log: logger}
	hs := &http.Server{
		Addr:              addr,
		Handler:           s.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	logger.Info("metrics-mcp listening", "addr", addr)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func healthcheck(addr string) int {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" {
		host = "127.0.0.1"
	}
	c := http.Client{Timeout: 3 * time.Second}
	r, err := c.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return 1
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// ---- data ----

// querier is what the tools read; the tests use a fake.
type querier interface {
	MetricsDaily(ctx context.Context, store string, since time.Time) ([]map[string]any, error)
	CollectorStatus(ctx context.Context) ([]map[string]any, error)
	SearchDaily(ctx context.Context, engine, site, kind string, since time.Time) ([]map[string]any, error)
	SearchIndex(ctx context.Context, engine, site string, since time.Time) ([]map[string]any, error)
	SearchURLs(ctx context.Context, engine, site, state string, limit int) ([]map[string]any, error)
	PulseDaily(ctx context.Context, since time.Time) ([]map[string]any, error)
	PulseRetention(ctx context.Context, since time.Time) ([]map[string]any, error)
}

type pgQuerier struct{ pool *pgxpool.Pool }

var metricCols = []string{"date", "store", "kind", "app_id", "country", "device", "source", "campaign", "downloads", "redownloads",
	"updates", "uninstalls", "active_devices", "impressions", "page_views", "units", "proceeds", "proceeds_ccy"}

func (p pgQuerier) MetricsDaily(ctx context.Context, store string, since time.Time) ([]map[string]any, error) {
	rows, err := p.pool.Query(ctx, `SELECT date::text, store, kind, app_id, country, device, source, campaign,
downloads, redownloads, updates, uninstalls, active_devices, impressions, page_views, units, proceeds::float8, proceeds_ccy
FROM metrics_daily WHERE date >= $1 AND ($2 = '' OR store = $2) ORDER BY date, store, kind, app_id, country`, since, store)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		r := make(map[string]any, len(vals))
		for i, v := range vals {
			// Empty key columns are '' in the table; the dashboard has always read them as empty cells.
			if s, ok := v.(string); ok && s == "" {
				v = nil
			}
			r[metricCols[i]] = v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p pgQuerier) CollectorStatus(ctx context.Context) ([]map[string]any, error) {
	rows, err := p.pool.Query(ctx, `SELECT store,
  to_char(max(at) FILTER (WHERE ok) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') AS last_ok_run,
  CASE WHEN store = 'search_seznam' THEN (SELECT max(date)::text FROM search_index WHERE engine = 'seznam')
       WHEN store LIKE 'search\_%' THEN (SELECT max(date)::text FROM search_daily s WHERE 'search_' || s.engine = r.store)
       ELSE (SELECT max(date)::text FROM metrics_daily m WHERE m.store = r.store) END AS last_day,
  count(*) FILTER (WHERE NOT ok AND at > now() - interval '2 days') AS failures_48h
FROM collector_runs r GROUP BY store ORDER BY store`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var store string
		var lastRun, lastDay *string
		var fails int64
		if err := rows.Scan(&store, &lastRun, &lastDay, &fails); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"store": store, "last_ok_run": lastRun, "last_day": lastDay, "failures_48h": fails})
	}
	return out, rows.Err()
}

var searchKinds = []string{"total", "page", "country", "device", "query"}

var searchCols = []string{"date", "engine", "site", "kind", "query", "page", "country", "device", "clicks", "impressions", "position"}

func (p pgQuerier) SearchDaily(ctx context.Context, engine, site, kind string, since time.Time) ([]map[string]any, error) {
	rows, err := p.pool.Query(ctx, `SELECT date::text, engine, site, kind, query, page, country, device, clicks, impressions, position::float8
FROM search_daily WHERE date >= $1 AND kind = $2 AND ($3 = '' OR engine = $3) AND ($4 = '' OR site = $4)
ORDER BY date, engine, site, impressions DESC`, since, kind, engine, site)
	if err != nil {
		return nil, err
	}
	return collect(rows, searchCols)
}

var indexCols = []string{"date", "engine", "site", "state", "pages"}

func (p pgQuerier) SearchIndex(ctx context.Context, engine, site string, since time.Time) ([]map[string]any, error) {
	rows, err := p.pool.Query(ctx, `SELECT date::text, engine, site, state, pages FROM search_index
WHERE date >= $1 AND ($2 = '' OR engine = $2) AND ($3 = '' OR site = $3) ORDER BY date, engine, site, pages DESC`, since, engine, site)
	if err != nil {
		return nil, err
	}
	return collect(rows, indexCols)
}

var urlCols = []string{"engine", "site", "url", "verdict", "state", "last_crawl", "checked_at"}

func (p pgQuerier) SearchURLs(ctx context.Context, engine, site, state string, limit int) ([]map[string]any, error) {
	rows, err := p.pool.Query(ctx, `SELECT engine, site, url, verdict, coalesce(nullif(coverage_state, ''), 'not_inspected'),
  to_char(last_crawl AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), to_char(inspected_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
FROM search_urls WHERE (in_sitemap OR engine = 'seznam') AND ($1 = '' OR engine = $1) AND ($2 = '' OR site = $2)
  AND ($3 = '' OR coalesce(nullif(coverage_state, ''), 'not_inspected') = $3)
ORDER BY engine, site, url LIMIT $4`, engine, site, state, limit)
	if err != nil {
		return nil, err
	}
	return collect(rows, urlCols)
}

var pulseCols = []string{"date", "app_id", "platform", "opens", "day_first", "week_first", "month_first"}

// Opens come from the raw events plus the daily aggregates of the pruned ones (an event is in exactly one of them).
const pulseDailySQL = `WITH o AS (
  SELECT day, app, coalesce(props->>'platform', '') AS platform, count(*) AS opens
  FROM telemetry.events WHERE name = 'app_open' AND NOT props @> '{"tester": true}' AND day >= $1::date GROUP BY 1, 2, 3
  UNION ALL
  SELECT day, app, platform, sum(count) FROM telemetry.events_daily
  WHERE name = 'app_open' AND NOT tester AND day >= $1::date GROUP BY 1, 2, 3
), x AS (
  SELECT day, app, platform, opens, 0 AS day_first, 0 AS week_first, 0 AS month_first FROM o
  UNION ALL
  SELECT day, app, platform, 0, day_first, week_first, month_first FROM telemetry.actives_daily WHERE day >= $1::date
)
SELECT day::text, app, platform, sum(opens)::bigint, sum(day_first)::bigint, sum(week_first)::bigint, sum(month_first)::bigint
FROM x GROUP BY day, app, platform ORDER BY day, app, platform`

func (p pgQuerier) PulseDaily(ctx context.Context, since time.Time) ([]map[string]any, error) {
	rows, err := p.pool.Query(ctx, pulseDailySQL, since)
	if err != nil {
		return nil, err
	}
	return collect(rows, pulseCols)
}

var retentionCols = []string{"install_week", "app_id", "platform", "installs", "d1", "d7", "d30"}

const pulseRetentionSQL = `SELECT install_week::text, app, platform,
  coalesce(sum(n) FILTER (WHERE day_index = 0), 0)::bigint, coalesce(sum(n) FILTER (WHERE day_index = 1), 0)::bigint,
  coalesce(sum(n) FILTER (WHERE day_index = 7), 0)::bigint, coalesce(sum(n) FILTER (WHERE day_index = 30), 0)::bigint
FROM telemetry.cohorts_daily WHERE install_week >= $1::date
GROUP BY install_week, app, platform ORDER BY install_week, app, platform`

func (p pgQuerier) PulseRetention(ctx context.Context, since time.Time) ([]map[string]any, error) {
	rows, err := p.pool.Query(ctx, pulseRetentionSQL, since)
	if err != nil {
		return nil, err
	}
	return collect(rows, retentionCols)
}

// collect turns rows into maps keyed by cols; empty strings become null like in metrics_daily.
func collect(rows pgx.Rows, cols []string) ([]map[string]any, error) {
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		r := make(map[string]any, len(vals))
		for i, v := range vals {
			if s, ok := v.(string); ok && s == "" {
				v = nil
			}
			r[cols[i]] = v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- MCP over HTTP ----

type server struct {
	q   querier
	log *slog.Logger
	now func() time.Time
}

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/mcp", s.serveMCP)
	return mux
}

func (s *server) serveMCP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
	case http.MethodGet, http.MethodDelete:
		// Stateless server: no server-initiated stream and no session to end.
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	var req rpcReq
	if err := json.Unmarshal(body, &req); err != nil || req.Method == "" {
		writeJSON(w, http.StatusBadRequest, rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}})
		return
	}
	if len(req.ID) == 0 { // a notification: nothing to answer
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rerr := s.dispatch(r.Context(), req)
	resp := rpcResp{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}
	writeJSON(w, http.StatusOK, resp)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type toolDef struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

var readOnly = map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}

var tools = []toolDef{
	{
		Name:  "metrics_daily",
		Title: "Daily app and web metrics",
		Description: "Rows of metrics_daily (one per date, store, kind, app, country, device, source, campaign): " +
			"downloads, redownloads, updates, uninstalls, active_devices, impressions, page_views, units, proceeds. " +
			"store: apple (App Store Sales), google (Google Play reports), steam (Steamworks sales: units = net units, proceeds = net USD), revenuecat (in-app purchases from RevenueCat: device = app_store | play_store, source = pass | other, units = transactions, proceeds = USD after store commission; the same purchases are already in apple and google, never add them up), web (Cloudflare analytics, app_id = domain).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"store": map[string]any{"type": "string", "enum": []string{"apple", "google", "steam", "revenuecat", "web"}, "description": "Only this store; all stores when left out."},
				"since": map[string]any{"type": "string", "description": "First date, YYYY-MM-DD, or a number of days back such as 30. Default 180 days."},
			},
			"additionalProperties": false,
		},
		Annotations: readOnly,
	},
	{
		Name:        "collector_status",
		Title:       "Collector freshness",
		Description: "Per store: time of the collector's last successful run (UTC), the last date in the data, and failed runs in the last 48 hours. Search engines appear as search_google, search_bing and search_seznam.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		Annotations: readOnly,
	},
	{
		Name:  "search_daily",
		Title: "Search engine clicks and impressions",
		Description: "Rows of search_daily for our websites from Google Search Console and Bing Webmaster Tools: clicks, impressions, " +
			"position (average, 1 = top; weight by impressions when aggregating; CTR = clicks / impressions). " +
			"kind total: one row per day and site (all queries). kind page: per day and page (may sum higher than total, a search " +
			"showing two pages counts for both). kind country and kind device: per day and country or device, Google only. Never sum across kinds. " +
			"kind query: per day, query, page, " +
			"country, device; Google leaves out anonymized queries here, so it sums lower than total. Bing page and query rows are weekly buckets. " +
			"Google country is ISO 3166 alpha-3 lowercase (cze). Data arrives with a 2–3 day delay.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"engine": map[string]any{"type": "string", "enum": []string{"google", "bing"}, "description": "Only this engine; both when left out."},
				"site":   map[string]any{"type": "string", "description": "Website, e.g. olin.now; all sites when left out."},
				"kind":   map[string]any{"type": "string", "enum": searchKinds, "description": "Default total."},
				"since":  map[string]any{"type": "string", "description": "First date, YYYY-MM-DD, or a number of days back such as 28. Default 90 days."},
			},
			"additionalProperties": false,
		},
		Annotations: readOnly,
	},
	{
		Name:  "search_index",
		Title: "Indexed pages",
		Description: "Daily index snapshot per engine and site: pages per state. Google: latest URL Inspection result of each sitemap URL " +
			"(states such as \"Submitted and indexed\", \"Crawled - currently not indexed\", not_inspected while the rotation catches up). " +
			"Bing: crawl counters of its latest day (in_index, crawled_pages, crawl_errors, blocked_by_robots_txt, …). " +
			"Seznam: the collector's daily snapshot (content, redirect, index, error) and Seznam's own history (indexed, downloaded, redirected, error). Never sum states.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"engine": map[string]any{"type": "string", "enum": []string{"google", "bing", "seznam"}, "description": "Only this engine; all when left out."},
				"site":   map[string]any{"type": "string", "description": "Website, e.g. olin.now; all sites when left out."},
				"since":  map[string]any{"type": "string", "description": "First date, YYYY-MM-DD, or a number of days back. Default 30 days."},
			},
			"additionalProperties": false,
		},
		Annotations: readOnly,
	},
	{
		Name:  "search_urls",
		Title: "Pages by index state",
		Description: "Latest known state of single pages. Seznam: the sample of pages with an error (state error) it returned last, " +
			"not all of them; the full count is in search_index. Google: latest URL Inspection result of each sitemap URL, state as in search_index. Bing has none.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"engine": map[string]any{"type": "string", "enum": []string{"google", "seznam"}, "description": "Only this engine; both when left out."},
				"site":   map[string]any{"type": "string", "description": "Website, e.g. olin.now; all sites when left out."},
				"state":  map[string]any{"type": "string", "description": "Only this state, e.g. error; all when left out."},
				"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 1000, "description": "Default 200."},
			},
			"additionalProperties": false,
		},
		Annotations: readOnly,
	},
	{
		Name:  "pulse_daily",
		Title: "App opens and active devices",
		Description: "Anonymous in-app measurement per UTC day, app and platform, tester builds excluded. opens: app_open events. " +
			"Active devices without an identifier: DAU = day_first of one day, WAU = week_first summed over a Monday-start week, " +
			"MAU = month_first summed over a calendar month. Never sum day_first across days. Only versions with ol1n_telemetry 0.2.0 or " +
			"newer send these flags, so opens with zero day_first means an older version, not zero devices.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"since": map[string]any{"type": "string", "description": "First date, YYYY-MM-DD, or a number of days back such as 30. Default 180 days."},
			},
			"additionalProperties": false,
		},
		Annotations: readOnly,
	},
	{
		Name:  "pulse_retention",
		Title: "Retention by install week",
		Description: "Weekly install cohorts per app and platform, tester builds excluded: installs (devices on day 0) and how many of them opened the app " +
			"exactly on day 1, 7 and 30 after installing. Young cohorts have d7 and d30 still incomplete. Needs ol1n_telemetry 0.3.0 in the app.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"since": map[string]any{"type": "string", "description": "First install week (its Monday), YYYY-MM-DD, or a number of days back such as 30. Default 180 days."},
			},
			"additionalProperties": false,
		},
		Annotations: readOnly,
	},
}

func (s *server) dispatch(ctx context.Context, req rpcReq) (any, *rpcErr) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		v := protocolVersion
		if p.ProtocolVersion != "" && p.ProtocolVersion < protocolVersion {
			v = p.ProtocolVersion // answer in the client's older version
		}
		return map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "store-metrics", "title": "Store metrics", "version": "1.0.0"},
			"instructions":    "Read-only metrics of Olin's apps (App Store, Google Play) and websites, loaded daily by the store-metrics collector.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcErr{-32602, "invalid params"}
		}
		return s.callTool(ctx, p.Name, p.Arguments)
	default:
		return nil, &rpcErr{-32601, "method not found: " + req.Method}
	}
}

func (s *server) callTool(ctx context.Context, name string, args map[string]any) (any, *rpcErr) {
	var rows []map[string]any
	var err error
	switch name {
	case "metrics_daily":
		store, _ := args["store"].(string)
		if store != "" && store != "apple" && store != "google" && store != "steam" && store != "revenuecat" && store != "web" {
			return toolError("store must be apple, google, steam, revenuecat or web"), nil
		}
		since, perr := parseSince(args["since"], s.clock())
		if perr != nil {
			return toolError(perr.Error()), nil
		}
		rows, err = s.q.MetricsDaily(ctx, store, since)
	case "collector_status":
		rows, err = s.q.CollectorStatus(ctx)
	case "search_daily", "search_index":
		engine, _ := args["engine"].(string)
		if engine != "" && engine != "google" && engine != "bing" && (engine != "seznam" || name != "search_index") {
			return toolError("engine must be google or bing (search_index also seznam)"), nil
		}
		site, _ := args["site"].(string)
		def := 90
		if name == "search_index" {
			def = 30
		}
		v := args["since"]
		if v == nil {
			v = float64(def)
		}
		since, perr := parseSince(v, s.clock())
		if perr != nil {
			return toolError(perr.Error()), nil
		}
		if name == "search_index" {
			rows, err = s.q.SearchIndex(ctx, engine, site, since)
			break
		}
		kind, _ := args["kind"].(string)
		if kind == "" {
			kind = "total"
		}
		if !slices.Contains(searchKinds, kind) {
			return toolError("kind must be one of " + strings.Join(searchKinds, ", ")), nil
		}
		rows, err = s.q.SearchDaily(ctx, engine, site, kind, since)
	case "search_urls":
		engine, _ := args["engine"].(string)
		if engine != "" && engine != "google" && engine != "seznam" {
			return toolError("engine must be google or seznam"), nil
		}
		site, _ := args["site"].(string)
		state, _ := args["state"].(string)
		limit := 200
		if v, ok := args["limit"]; ok {
			f, isNum := v.(float64)
			if !isNum || f < 1 || f > 1000 || f != float64(int(f)) {
				return toolError("limit must be a whole number 1–1000"), nil
			}
			limit = int(f)
		}
		rows, err = s.q.SearchURLs(ctx, engine, site, state, limit)
	case "pulse_daily", "pulse_retention":
		since, perr := parseSince(args["since"], s.clock())
		if perr != nil {
			return toolError(perr.Error()), nil
		}
		if name == "pulse_daily" {
			rows, err = s.q.PulseDaily(ctx, since)
		} else {
			rows, err = s.q.PulseRetention(ctx, since)
		}
	default:
		return nil, &rpcErr{-32602, "unknown tool: " + name}
	}
	if err != nil {
		s.log.Error("query failed", "tool", name, "err", err)
		return toolError("database query failed"), nil
	}
	payload := map[string]any{"rows": rows}
	text, _ := json.Marshal(payload)
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(text)}},
		"structuredContent": payload,
	}, nil
}

func toolError(msg string) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": msg}}, "isError": true}
}

func (s *server) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// parseSince accepts YYYY-MM-DD or a whole number of days back (number or string); default 180 days.
func parseSince(v any, now time.Time) (time.Time, error) {
	day := func(n int) time.Time { return now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -n) }
	switch x := v.(type) {
	case nil:
		return day(180), nil
	case float64:
		if x < 0 || x > 3650 || x != float64(int(x)) {
			return time.Time{}, fmt.Errorf("since: days back must be a whole number 0–3650")
		}
		return day(int(x)), nil
	case string:
		x = strings.TrimSpace(x)
		if x == "" {
			return day(180), nil
		}
		if n, err := strconv.Atoi(x); err == nil {
			return parseSince(float64(n), now)
		}
		t, err := time.Parse("2006-01-02", x)
		if err != nil {
			return time.Time{}, fmt.Errorf("since: use YYYY-MM-DD or a number of days")
		}
		return t, nil
	default:
		return time.Time{}, fmt.Errorf("since: use YYYY-MM-DD or a number of days")
	}
}
