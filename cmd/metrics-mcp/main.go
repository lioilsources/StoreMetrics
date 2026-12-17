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
	"strconv"
	"strings"
	"syscall"
	"time"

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
  (SELECT max(date)::text FROM metrics_daily m WHERE m.store = r.store) AS last_day,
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
			"store: apple (App Store Sales), google (Google Play reports), web (Cloudflare analytics, app_id = domain).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"store": map[string]any{"type": "string", "enum": []string{"apple", "google", "web"}, "description": "Only this store; all stores when left out."},
				"since": map[string]any{"type": "string", "description": "First date, YYYY-MM-DD, or a number of days back such as 30. Default 180 days."},
			},
			"additionalProperties": false,
		},
		Annotations: readOnly,
	},
	{
		Name:        "collector_status",
		Title:       "Collector freshness",
		Description: "Per store: time of the collector's last successful run (UTC), the last date in the data, and failed runs in the last 48 hours.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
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
		if store != "" && store != "apple" && store != "google" && store != "web" {
			return toolError("store must be apple, google or web"), nil
		}
		since, perr := parseSince(args["since"], s.clock())
		if perr != nil {
			return toolError(perr.Error()), nil
		}
		rows, err = s.q.MetricsDaily(ctx, store, since)
	case "collector_status":
		rows, err = s.q.CollectorStatus(ctx)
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
