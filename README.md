# store-metrics

Denní collector metrik appek (App Store, Google Play, Steam) do Postgresu na domácím serveru. Jedna Go binárka, spouštěná user systemd timerem, plus CSV export pro dashboard.

Vedle toho příjemce anonymního měření z appek (`telemetry-ingest`, sekce [Měření](#měření)): události jdou do téže databáze, takže jeden dotaz spojí stažení z obchodu s prvním spuštěním.

## Jak běží

- Binárka `~/deploy/store-metrics/bin/store-metrics`, user systemd timer `store-metrics.timer` jednou denně v 10:00 (Apple vydává předchozí den ráno, Play s několikadenním zpožděním).
- Postgres `store-metrics-db` (compose v `~/deploy/store-metrics`), adresa a datový adresář přes `DB_BIND` a `DB_DIR` v `.env`, DB `store_metrics`.
- Tajemství jen na serveru: `.env` (600) a `secrets/` (700): App Store Connect API klíč (role Finance), Play service account JSON.
- Raw reporty v `RAW_DIR`, export pro dashboard v `EXPORT_CSV` (posledních 6 měsíců).
- Databáze jde kdykoli znovu postavit z raw reportů a API: smazat obsah `DB_DIR`, `docker compose up -d`, spustit collector.
- Každý běh se zapisuje do tabulky `collector_runs`.

## Zdroje

| Store | Report | kind | Poznámka |
|---|---|---|---|
| Apple | Sales SUMMARY DAILY | `sales` | stažení, opakovaná stažení, aktualizace, IAP + výnos; den, který už je načtený, se nestahuje znovu |
| Google | `stats/installs/*_country.csv` | `installs` | uživatelské instalace/odinstalace, aktivní zařízení |
| Google | `stats/store_performance/*_country.csv` | `store_performance` | návštěvy listingu (`page_views`), akvizice (`downloads`) |
| Google | `stats/store_performance/*_traffic_source.csv` | `traffic` | totéž po zdroji a UTM kampani (QR) |
| Google | `sales/salesreport_*.zip` | `sales` | nákupy (`units`, refundace −1) a cena bez DPH před poplatkem Googlu (`proceeds`); zip se neukládá, obsahuje město a PSČ kupujícího |
| Steam | Partner Financials API (`GetChangedDatesForPartner`, `GetDetailedSales`) | `sales` | po dnech, zemích (`country`) a platformách (`device`): `units` = prodané kusy po vrácení, `downloads` = aktivace (i klíče), `proceeds` = čisté tržby v USD po vrácení a DPH, před podílem Valve; jen s `STEAM_FINANCIAL_KEY`, appky podle `steam_app_id` v `apps.yaml` |
| RevenueCat | REST API v2, graf `revenue` (`revenue_type` proceeds, po dnech) | `purchases` | nákupy v appkách po dnech a appkách: `device` = obchod (`app_store`, `play_store`), `source` = `pass` (Ol1n Pass, produkty `com.ol1n.pass.*` a `pass_*`) nebo `other`, `units` = transakce po refundaci, `proceeds` = USD po provizi obchodu a daních; jen s `RC_STATS_KEY`. Tytéž nákupy jsou i v `apple` a `google` `sales`, nesčítat |
| Web | Cloudflare zóny webů (`httpRequests1dGroups`) | `zone` | po dnech: `impressions` = požadavky, `page_views` = zobrazení, `active_devices` = unikátní návštěvníci; počítá i boty |
| Web | totéž po zemích | `zone_country` | `impressions` = požadavky |
| Web | Cloudflare Web Analytics (`rumPageloadEventsAdaptiveGroups`) | `visits` | skutečné prohlížeče: `page_views` = načtení stránky, `impressions` = návštěvy, `source` = host + cesta, `campaign` = odkazující doména |

### Hodnocení a recenze

| Store | Zdroj | Tabulka | Poznámka |
|---|---|---|---|
| Apple | veřejné iTunes lookup API po obchodech (`RATINGS_COUNTRIES`, výchozí cz, sk, us, gb, de) | `ratings_daily` | denní snímek: průměr a počet hodnocení všech verzí; bez klíče, mezi dotazy 3 s |
| Google | `stats/ratings/*_overview.csv` a `*_country.csv` | `ratings_daily` | denní a celkový průměr (`daily_avg`, `avg_rating`), počty export nemá; `country` = '' je přehled |
| Apple | App Store Connect `customerReviews` | `reviews` | jen s `APPLE_REVIEWS_KEY_ID`: klíč s rolí Admin, App Manager nebo Customer Support (klíč Finance dostane 403); posledních 200 recenzí na appku |
| Google | Play Developer API `reviews.list` | `reviews` | jen s `PLAY_REVIEWS=1` a oprávněním „Reply to reviews“ u servisního účtu; Play vrací jen poslední týden, historie roste od prvního běhu |

Recenze se ukládají bez jména a ID autora; nová verze textu nebo odpověď přepíše starou. Veřejný RSS feed recenzí Applu už nic nevrací, proto jen přes API. `store-metrics -only ratings` načte jen tohle, `store-metrics ratings [--since 30d]` vypíše poslední hodnocení a recenze v Markdownu.

Weby (`store` = `web`, `app_id` = doména, např. `olin.now`, `ol1n.com`) se načítají, jen když je v `.env` `CF_API_TOKEN` (token jen pro čtení: Zone → Analytics → Read pro každou zónu a Account → Account Analytics → Read) a `CF_SITES` (`app:zone_id[:site_tag]`, odděleno čárkou); `visits` navíc potřebuje `CF_ACCOUNT_ID` a site tag zapnutého Web Analytics. Každý běh přepíše posledních 30 dní. Zóna ol1n.com zahrnuje i subdomény služeb za tunelem (llm, comfyui, status), její požadavky tedy nejsou jen web.

### Vyhledávače

| Vyhledávač | Zdroj | Tabulka | Poznámka |
|---|---|---|---|
| Google | Search Console `searchAnalytics.query` | `search_daily` | `kind` total (den), page (den × stránka), country (den × země), device (den × zařízení) a query (den × dotaz × stránka × země × zařízení; Google v něm vynechává anonymizované dotazy, součet je proto nižší než total). Každý běh přepíše posledních `GSC_DAYS` dní (výchozí 10, data mají zpoždění 2–3 dny), první běh webu načte 480 dní. Země je ISO alpha-3 malými písmeny (`cze`). |
| Google | Search Console URL Inspection | `search_urls`, `search_index` | API nemá souhrnný přehled indexace (Page indexing). Proto se denně zkontroluje `GSC_INSPECT_PER_DAY` URL ze sitemapy (výchozí 200, limit Googlu je 2000 na web a den), nejdřív nezkontrolované, pak nejstarší. `search_index` je denní souhrn posledního výsledku všech URL podle stavu („Submitted and indexed“, „Crawled - currently not indexed“, `not_inspected`…). Sitemap: `https://<doména>/sitemap.xml`, jinou nastaví `SEARCH_SITEMAP_<WEB>` (např. `SEARCH_SITEMAP_OLIN_NOW`). |
| Bing | Webmaster API (JSON): `GetRankAndTrafficStats`, `GetPageStats`, `GetQueryStats` | `search_daily` | total po dnech, page a query v týdenních blocích (`date` = den bloku podle Bingu). Bing vrací celou svou historii (cca 6 měsíců), přepisuje se celý vrácený rozsah. |
| Bing | `GetCrawlStats` | `search_index` | čítače posledního dne: `in_index`, `crawled_pages`, `crawl_errors`, `blocked_by_robots_txt`… |
| Seznam | Webmaster API `/web/documents` | `search_index`, `search_urls` | denní snímek: `content`, `redirect`, `index`, `error`. Do `search_urls` jde adresy s chybou, které Seznam vrátí (u olin.now 12/2026 všech 225, úplnost není zaručená), pokaždé se nahradí. |
| Seznam | Webmaster API `/web/documents-history` | `search_index` | historie: `indexed`, `downloaded` (totéž `doc_count`), `content`, `redirected`, `error`. Nemá každý den a zpožďuje se asi o 3 dny; `indexed` odpovídá `index` ze snímku. První běh načte až 480 dní (olin.now: od 22. 10. 2026), další posledních 30. Stavy se nesčítají. |

Stránky, země a zařízení se stahují každé zvlášť: když se u malého webu spojí stránka se zemí, Google většinu řádků bez upozornění vynechá (olin.now: ze 210 zobrazení zbylo 36). Přes různé `kind` se nesčítá. Součet page může být vyšší než total, protože hledání, které ukáže dvě naše stránky, se počítá u obou.

`position` je průměrná pozice (1 = nahoře). Při sčítání váž zobrazeními, CTR = kliky / zobrazení. Běh: `store-metrics -only search`. Načítá se jen to, co je v `.env` nastavené:

- `GSC_SITES=olin.now=sc-domain:olin.now,ol1n.com=sc-domain:ol1n.com` (web = vlastnictví v Search Console). Servisní účet z `GOOGLE_SA_JSON` (nebo `GSC_SA_JSON`) musí být v Search Console přidaný jako uživatel daného vlastnictví (stačí omezená oprávnění).
- `BING_SITES=olin.now=https://olin.now/` a `BING_API_KEY` (Bing Webmaster Tools → Settings → API Access). Microsoft 31. 8. 2026 vypnul varianty SOAP a POX, sběr používá JSON. Kdyby přestal fungovat i ten, běh zapíše chybu do `collector_runs` (`search_bing`) a ostatní zdroje pokračují.
- `SEZNAM_API_KEY` a `SEZNAM_SITE` (výchozí `olin.now`). Klíč ze Seznam Webmasteru patří k jednomu webu, proto se web v požadavku neposílá.

Seznam přes API vrací jen procházení a indexaci, ne dotazy ani kliky, v `search_daily` proto není.

Steam se načítá, jen když je v `.env` `STEAM_FINANCIAL_KEY`: Web API klíč skupiny se zapnutým Financial API (Steamworks → Users & Permissions → Manage Groups). Collector se ptá jen na dny, které se od minulého běhu změnily (highwatermark v tabulce `source_state`), a každý takový den přepíše celý. `-reload` nebo smazání řádku `steam_sales_hwm` načte celou historii. Wishlisty Steam přes API nedává.

RevenueCat se načítá, jen když je v `.env` `RC_STATS_KEY`: vlastní secret API key v2 jen pro čtení (Charts metrics a Project configuration), ne klíč pass-api. Každý běh přepíše posledních 35 dní (refundace mění starší dny). Nejdřív jeden dotaz za celý projekt; když v okně nejsou žádné tržby, víc se neptá. Jinak čte každou appku dvakrát (vše a jen Pass), s pauzou kvůli limitu 25 dotazů za minutu. Appku RevenueCat páruje podle bundle id (`apple_skus`) a balíčku (`play_package`) v `apps.yaml`; nespárované vypíše do `collector_runs`.

`downloads` se nesčítá přes různé `kind` (u Play znamená jednou instalace, jednou akvizici z listingu).

Které appky se načítají, určuje `apps.yaml` (Apple SKU a Play package name). Identifikátory můžou být uvedené i u appky, která ještě není v obchodě: neznámé SKU nebo balíček prostě nic nenačtou. Id slouží i pro klíče měření.

Po přidání appky do `apps.yaml` se historie načte jednorázově přes `store-metrics -reload -apple-days 400`. Apple znovu použije uložené TSV z `raw/apple`, Google načte všechny měsíce z bucketu.

## Vývoj a nasazení

```
make test                     # go vet + go test
make deploy HOST=<ssh host>   # build pro linux/amd64, rsync obou binárek, apps.yaml, compose, Caddyfile a unitů
```

Když už běží služby měření, `make deploy` je po nahrání restartuje (`--no-deps`, databáze zůstane, jak je).

`.env` a `secrets/` se nasazují ručně jednou (vzor `deploy/env.example`), `make deploy` je nikdy nepřepisuje.

## Ruční běh na serveru

```
cd ~/deploy/store-metrics && set -a && . ./.env && set +a && ./bin/store-metrics [-only apple|google|web|ratings|search]
journalctl --user -u store-metrics -n 50
```

## Konektor

`metrics-mcp` je MCP server jen pro čtení (Streamable HTTP, bez stavu) nad stejnou databází. Je to konektor, přes který dashboard App Metrics na claude.ai načítá data živě, takže se nic nenahrává ručně. Nástroje: `metrics_daily` (`store` apple | google | web, `since` YYYY-MM-DD nebo počet dní, výchozí 180) vrací řádky `metrics_daily` se stejnými sloupci jako CSV export; `collector_status` vrací po storech poslední úspěšný běh, poslední den v datech a chyby za 48 h (vyhledávače jako `search_google`, `search_bing` a `search_seznam`); `search_daily` (`engine`, `site`, `kind` total | page | country | device | query, `since`, výchozí 90 dní) vrací kliky, zobrazení a pozice z vyhledávačů; `search_index` (`engine`, `site`, `since`, výchozí 30 dní) vrací denní stav indexace; `search_urls` (`engine` google | seznam, `site`, `state`, `limit`, výchozí 200) vrací stránky podle stavu, např. vzorek stránek s chybou na Seznamu; `pulse_daily` (`since`, výchozí 180 dní) vrací po dnech, appkách a platformách otevření appky a příznaky aktivních zařízení (DAU, WAU, MAU); `pulse_retention` (`since`) vrací návratnost po týdnech instalace (D1, D7, D30). Klient neposílá SQL, server spouští pevné dotazy v transakci jen pro čtení.

Běží jako služba `mcp` (profil `telemetry`) za stejným tunelem a Caddy, ale jen na hostname `MCP_HOST` z `.env`; bez něj je cesta zavřená. Přihlášení dělá Cloudflare Access (aplikace typu MCP server s OAuth), server sám žádné nemá. Proto se hostname do tunelu přidává až po Access aplikaci.

Zprovoznění:

1. `MCP_HOST=<hostname>` do `.env`, `make deploy`.
2. Cloudflare Zero Trust → Access → Applications: MCP server na `https://<hostname>/mcp`, politika jen pro vlastní účet.
3. Tunel `store-metrics-telemetry` → Public hostname `<hostname>` → `http://caddy:80`.
4. claude.ai → Nastavení → Konektory → Přidat vlastní konektor: `https://<hostname>/mcp`.

## Měření

Appky posílají anonymní události (protokol v1) na vlastní adresu. Cesta:

```
appka ─ HTTPS ─► Cloudflare ─ tunel ─► cloudflared ─► caddy:80 ─► ingest:8080 ─► db (schéma telemetry)
```

Všechno běží v `docker-compose.yml` pod profilem `telemetry`, bez portů na hostu. Zásady: žádná IP (ani v DB, ani v lozích), žádný trvalý identifikátor, žádný volný text. ID relace je náhodné a žije jen v paměti appky.

### Protokol v1

Specifikace je v repu klientského balíčku [`lioilsources/Ol1nTelemetry`](https://github.com/lioilsources/Ol1nTelemetry), `docs/protocol.md`. Tady jen to, co příjemce vynucuje (`internal/telemetry/protocol.go`):

```
POST /v1/batch
Content-Type: application/json
X-Telemetry-Key: <klíč appky>

{"v":1,"app":"lexify","events":[{"n":"app_open","t":"2026-11-14T10:00:00.000Z","s":"<32 hex>","i":1,"p":{…}}]}
```

| Pravidlo | Hodnota |
|---|---|
| Tělo | do 64 kB (Caddy i Go) |
| `app` | `^[a-z][a-z0-9-]{1,31}$`, id z `apps.yaml`, musí sedět s klíčem |
| Události v dávce | 1 až 100 (prázdné `events` je 400) |
| Název `n` a klíče vlastností | `^[a-z][a-z0-9_]{1,39}$` |
| Relace `s` | 32 hex znaků |
| Pořadí `i` | nepovinné, celé číslo 1 až 10⁹; s ním se duplicita `(app, s, i)` přeskočí (i uvnitř jedné dávky), bez něj se nekontroluje |
| Vlastnosti `p` | povinný objekt, do 32 položek; hodnota je `true`/`false`, celé číslo 0 až 10⁹ nebo řetězec `^[A-Za-z0-9_.+-]{1,40}$` |
| Čas `t` | RFC 3339 v UTC (`…Z`); víc než 10 minut v budoucnosti se nahradí časem příjmu, starší než 30 dní se zahodí |
| `campaign` u `app_open` | musí být v `qr_placements`, jinak se uloží `other` |
| Neznámá pole obálky a události | ignorují se (dopředná kompatibilita) |

Odpovědi:

| Kód | Kdy | Klient |
|---|---|---|
| 204 | přijato (i když se jednotlivé vadné události zahodily) | hotovo |
| 400 | nečitelný JSON, špatné `v` nebo `app`, `events` chybí, je prázdné nebo má víc než 100 položek, `Content-Type` není JSON | zahodí dávku |
| 401 | chybí klíč, neznámý nebo zneplatněný klíč, `app` nesedí s klíčem | zahodí dávku |
| 413 | tělo nad 64 kB | zahodí dávku |
| 429 | omezení četnosti na IP (v paměti, 60/min) nebo denní strop appky (200 000 událostí) | zkusí později |
| 503 | databáze nedostupná | zkusí později |

Vadná událost uvnitř jinak platné dávky (volný text, objekt, desetinné číslo, špatný název, starý čas) se zahodí sama, zbytek dávky se uloží. Kolik čeho přišlo a proč se odmítlo, je po dnech v `telemetry.ingest_stats`.

Testovací dávky: `internal/telemetry/testdata/protocol/` je kopie `testdata/` z Ol1nTelemetry v0.1.0 včetně `cases.json` s očekávanými výsledky, test `TestProtocolCases` je proti příjemci ověřuje. Při změně protokolu se kopie obnoví z balíčku. Vlastní dávky příjemce (cizí klíč, volný text, posun času, duplicity, kampaň) jsou o úroveň výš. Testy nesahají na síť ani na databázi (úložiště je za rozhraním `Store`).

### Data

Schéma `telemetry` v databázi `store_metrics` (`internal/db/telemetry.sql`, idempotentní, spouští se při každém startu stejně jako `schema.sql`):

| Tabulka | Obsah |
|---|---|
| `telemetry.apps` | id appky, otisk klíče (SHA-256), ukládat zemi ano/ne, doba uchování (výchozí 365 dní) |
| `telemetry.events` | app, čas příjmu, čas události, den, relace, pořadí, název, země (`CF-IPCountry`), `props jsonb` |
| `telemetry.ingest_stats` | denní počty požadavků a událostí podle výsledku (`accepted`, `duplicate`, `bad_props`, `bad_key`, …) |
| `telemetry.events_daily` | denní agregáty smazaných událostí (název, platforma, verze, země, tester) bez ID relace; zůstávají napořád |
| `telemetry.actives_daily` | pulse: denní součty příznaků `day_first`, `week_first`, `month_first` z `app_open` (den, appka, platforma); zůstávají napořád |
| `telemetry.cohorts_daily` | týdenní kohorty: počet `app_open` s `day_first` podle (pondělí týdne instalace, `day_index`, appka, platforma); zůstávají napořád |

`app_open` s `first_session: true` (ne od testerů) přičte jedničku do `first_open` (den, appka, platforma, kampaň).

`app_open` z `ol1n_telemetry` ≥ 0.2.0 nese příznaky prvního otevření dne, týdne (od pondělí) a měsíce v místním čase zařízení. Každý přijatý (ne od testerů) přičte své příznaky do `telemetry.actives_daily`. Z toho jsou aktivní instalace bez identifikátoru (pulse, plán LIVEOPS §6.2): DAU = `day_first` dne, WAU = součet `week_first` za týden, MAU = součet `month_first` za měsíc. Den je UTC den události, takže okraje týdne a měsíce se o časové pásmo liší.

Od `ol1n_telemetry` 0.3.0 nese `app_open` s `day_first` i kohortu: `install_week` (týden instalace, převede se na jeho pondělí) a `day_index` (dny od instalace, strop 400). Každý přičte 1 do `telemetry.cohorts_daily`. Retence D*n* kohorty W = počet s (W, n) / počet s (W, 0). `store-metrics pulse` ukazuje D1, D7 a D30 posledních 12 dokončených týdnů; procenta až od 100 instalací v kohortě.

```
store-metrics pulse                    # DAU včera, ø 7 dní, WAU minulý týden, MAU minulý a tento měsíc, retence kohort, všechny appky
store-metrics report <app> --since 90d # oddíl 9 pulse po dnech/týdnech/měsících, oddíl 10 LiveOps (core_action, hodnocení, dropy)
```

Uchování: `ingest` jednou denně smaže syrové události starší než `retention_days` appky a sečte je do `events_daily`. Ručně: `store-metrics telemetry prune`. Změna uchování nebo vypnutí země pro appku: `UPDATE telemetry.apps SET retention_days = …, store_country = false WHERE id = '…'`.

### Klíče

Klíč odděluje appky, drží forky a lokální buildy tiché a jde zneplatnit. Není to silné tajemství (je v binárce appky). V databázi je jen jeho otisk; `app` musí být id z `apps.yaml`.

```
./bin/store-metrics telemetry key new <app>      # vypíše klíč jednou na stdout; existující klíč nahradí
./bin/store-metrics telemetry key revoke <app>   # všechny vydané verze přestanou posílat do minuty
```

Klíč jde do GitHubu jen rourou, nikdy do chatu ani do souboru (viz níže).

### Report

```
./bin/store-metrics report <app> [--since 7d|36h|2026-11-01]
```

Vypíše Markdown tabulky pro osm otázek plánu měření: trychtýř první relace, čas na obrazovkách (medián, p90), kde a po jak dlouhé době relace končí, milníky návratu (2., 3., 6., 11. relace; den 1+, 2+, 7+, 30+), toky `<x>_start`/`<x>_end`, chyby, klepnutí na nedostupné, dlouhé pobyty bez akce a přeskakování A → B → A, přijetí funkcí (`feature_snapshot`, `feature_use`), čas v pásmech relace 6–10 a 11+, stažení z obchodů proti prvním spuštěním a první spuštění podle kampaně. Testerské buildy (`tester: true`) jsou venku. Pod 100 položek ukazuje jen počty, ne procenta. SQL je v `internal/telemetry/report.go`.

Ze stroje s přístupem:

```
ssh <server> 'cd ~/deploy/store-metrics && set -a && . ./.env && set +a && ./bin/store-metrics report lexify --since 7d'
```

### Zapnutí (jednou, ručně)

1. **`.env` na serveru doplnit o `DB_DIR` a `DB_BIND`** s hodnotami, které dnes stojí natvrdo v nasazeném `docker-compose.yml` (datový adresář a adresa portu 5441). Repo verze compose je čte z `.env`; bez nich by po `make deploy` další `docker compose up` založil prázdnou databázi v `./db`.
2. **Tunel a DNS:** nový pojmenovaný tunel pro měření (`cloudflared tunnel create store-metrics-telemetry` a `cloudflared tunnel route dns store-metrics-telemetry <adresa>`, nebo totéž v Cloudflare Zero Trust). Cíl `http://caddy:80` nastavuje compose přes `TUNNEL_URL`, tunel tedy nepotřebuje vlastní pravidla. Token (`cloudflared tunnel token store-metrics-telemetry`) do `.env` jako `TELEMETRY_TUNNEL_TOKEN`, rovnou rourou, ne přes chat.
3. **`.env`:** `COMPOSE_PROFILES=telemetry` (případně `TELEMETRY_RATE_PER_MIN`, `TELEMETRY_DAILY_CAP`). `POSTGRES_PASSWORD` musí být bez znaků, které se v URL escapují.
4. **Nasazení:** `make deploy HOST=<server>`, pak na serveru `cd ~/deploy/store-metrics && docker compose up -d --no-deps ingest caddy cloudflared`.
5. **Kontrola:** `docker compose ps` (ingest `healthy`), `curl -fsS https://<adresa>/healthz` vrátí `ok`, `docker stats --no-stream` u tří nových kontejnerů dohromady pod 136 MB.
6. **Klíč appky do GitHubu** (až po zveřejnění nové politiky soukromí appky a vyplnění formulářů v obchodech):

   ```
   ssh <server> 'cd ~/deploy/store-metrics && set -a && . ./.env && set +a && ./bin/store-metrics telemetry key new <app>' \
     | gh secret set TELEMETRY_KEY -R lioilsources/<repo appky>
   printf '%s' 'https://<adresa>' | gh secret set TELEMETRY_HOST -R lioilsources/<repo appky>
   ```

   Pro víc appek najednou: `TELEMETRY_HOST=https://<adresa> deploy/telemetry-provision <id>=<repo> …` (klíč jde ze serveru rovnou do `gh`, nevypisuje se).

7. **Zkouška:** dávka s klíčem testovací appky dá 204 a je v `telemetry.events`; špatný klíč 401, špatný tvar 400; `SELECT count(*) FROM telemetry.events WHERE props::text ~ '\d+\.\d+\.\d+\.\d+'` je 0.

Rozpočet paměti (limity v compose): ingest 40 MB (`GOMEMLIMIT` 28 MiB), caddy 48 MB, cloudflared 48 MB, celkem 136 MB. Naměřeno po spuštění na serveru (15. 11. 2026): ingest 12 MB, caddy 31 MB, cloudflared 24 MB.

Vypnutí: `store-metrics telemetry key revoke <app>` pro jednu appku, `docker compose stop ingest caddy cloudflared` pro všechno (klienti drží frontu a pošlou později).
