# store-metrics

## Účel
Denní sběr metrik appek (App Store, Google Play, Steam, RevenueCat), webů (Cloudflare) a vyhledávačů
(Search Console, Bing, Seznam) do Postgresu, plus příjemce anonymní telemetrie z appek (`telemetry-ingest`)
a MCP konektor jen pro čtení (`metrics-mcp`) pro dashboard na claude.ai. Go, tři binárky, user systemd timer.

## Build a test
```bash
make test                     # go vet + go test (gate před pushem)
make build                    # linux/amd64 → bin/{store-metrics,telemetry-ingest,metrics-mcp}
make deploy HOST=<ssh host>   # test + build + rsync binárek, apps.yaml, compose, Caddyfile, unitů
```
`.env` a `secrets/` se na server dávají ručně jednou (vzor `deploy/env.example`); `make deploy` je nepřepisuje.

## Mapa
- `cmd/store-metrics/` — kolektor a CLI (`pulse`, `report <app>`, `ratings`, `telemetry key new|revoke|prune`).
- `cmd/telemetry-ingest/`, `internal/telemetry/` — příjem protokolu v1 (`protocol.go`), report (`report.go`).
- `cmd/metrics-mcp/` — MCP server (pevné dotazy, read-only transakce).
- `internal/{apple,google,steam,revenuecat,cloudflare,search,export}/` — zdroje a export CSV.
- `internal/db/` — `schema.sql`, `telemetry.sql` (idempotentní, běží při každém startu).
- `apps.yaml` — registr appek (Apple SKU, Play package, `steam_app_id`, `kids`).
- `deploy/` — compose (profil `telemetry`), Caddyfile, systemd unity, `telemetry-provision`.
- `Prompts/` — `00-STORE_PLAN.md`, `01-ANALYTICS_PLAN.md`.

## Invarianty
- Tajemství jen na serveru (`.env` 600, `secrets/` 700); nikdy do repa, chatu ani logů.
- Telemetrie: žádná IP, žádný trvalý identifikátor, žádný volný text; hodnoty vlastností jen `true/false`, celé číslo nebo řetězec `^[A-Za-z0-9_.+-]{1,40}$`.
- `internal/telemetry/testdata/protocol/` je kopie z `lioilsources/Ol1nTelemetry`; při změně protokolu obnovit z balíčku (test `TestProtocolCases`).
- `downloads` ani `proceeds` se nesčítají přes různé `kind`; RevenueCat nákupy jsou i v `apple`/`google` `sales`, nesčítat.
- Databáze jde kdykoli znovu postavit z raw reportů (`-reload`); schéma jen idempotentní (`IF NOT EXISTS`).
- Google `sales` zip se neukládá (obsahuje město a PSČ kupujícího); recenze bez jména a ID autora.
- ID appky v `apps.yaml` je zároveň klíč měření a musí sedět s `app` v dávce.

## Kam dál
- `README.md` — zdroje, hodnocení, vyhledávače, konektor, protokol v1, uchování, report.
- `Prompts/00-STORE_PLAN.md` (hygiena obchodů), `Prompts/01-ANALYTICS_PLAN.md` (analytika, QR).
