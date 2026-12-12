# ANALYTICS_PLAN.md — denní metriky appek (Apple + Google) a QR attribution

Handoff pro Claude Code. Cíl: každý den dostat do jedné DB a dashboardu impressions, engagement, downloads a platby pro všechny appky v produkci, filtrovatelně per appka / store / region / zdroj / kampaň (QR místo).

## 1. Cíle a mimo rozsah

- Denní sběr z App Store Connect a Google Play do jednoho schématu.
- Dashboard s filtry a highlightem (appka, store, země/region, zdroj, kampaň, období).
- Attribution osobně distribuovaných QR kódů (Chřestýš, škola, hospoda, ...).
- Mimo rozsah: tracking SDK třetích stran, individuální sledování uživatelů. Appky zůstávají ad-free a bez trackingu, sbírají se jen agregáty.

## 2. Architektura

```
Apple APIs ─┐
Google GCS ─┼─► Go collector (cron 1×/den) ─► Postgres (nebo DuckDB) ─► Grafana/Metabase → později vlastní web
QR shortlink┤        raw + normalizované, idempotentní upserty
first-open ping ┘
```

- Kde běží: Mac Mini / Spark, vedle stávajícího stacku. Cron 1×/den (Apple data mají zpoždění, počítej s 1–2 dny).
- Ukládat vždy raw odpověď (soubor) i normalizované řádky. Při změně schématu jde přepočítat.
- Konfigurace appek: `apps.yaml` (název, apple_app_id, bundle_id, google_package, status=production).

## 3. Zdroje dat

### Apple
- **Auth:** App Store Connect API klíč (Users and Access → Integrations), JWT ES256, platnost tokenu max 20 min.
- **Analytics Reports API:** asynchronní. Jednou `POST /v1/analyticsReportRequests` (ONGOING), pak denně stahovat instance reportů (kategorie App Store Engagement, App Store Commerce, App Usage, Frameworks). Rozpad po zemích, zařízeních, zdroji (App Store Search / Browse / Web Referrer / App Referrer), kampaních.
- **Sales and Trends:** `GET /v1/salesReports` (SALES, SUMMARY, DAILY) — stažení, IAP, proceeds po zemích. Zdroj pravdy pro peníze a počty stažení.
- **Finance reports:** měsíční, pro účetnictví OSVČ.
- Poznámky: Analytics zahrnuje jen uživatele, kteří sdílejí data s vývojáři, a skrývá malé hodnoty (prahy soukromí). Sales je kompletní. Čísla se nebudou přesně shodovat; v dashboardu to popsat.

### Google Play
- **Reporty do GCS:** Play Console → Download reports → Statistics, bucket `pubsite_prod_rev_...`. Service account s přístupem k bucketu (Cloud Storage Viewer) a k Play Console (View app information and download bulk reports).
- CSV: `installs`, `ratings`, `crashes`, `store_performance` (zobrazení, návštěvy listingu, konverze; po zemích a zdrojích vč. UTM), `retained_installers`.
- **Finance:** `earnings` a `estimated_sales` (měsíčně) v bucketu.
- **Play Developer Reporting API:** crash a ANR rate (volitelné).
- CSV jsou v UTF-16, měsíční soubory se v průběhu měsíce přepisují → upsert podle (date, app, dimenze).

## 4. Sjednocené schéma

Tabulka faktů `metrics_daily`:

| sloupec | popis |
|---|---|
| date | UTC den |
| store | apple / google |
| app_id | interní id z apps.yaml |
| country | ISO kód (region se dopočítá z mapy zemí) |
| source | search / browse / web / app_referrer / qr / campaign / other |
| campaign | např. `chrestys`, `skola-x`, `hospoda-y` (jinak NULL) |
| impressions | zobrazení v obchodě |
| page_views | návštěvy product page / listingu |
| downloads | first-time downloads / nové instalace |
| redownloads | opakovaná stažení |
| sessions | aktivní použití |
| crashes | počet pádů |
| units | zaplacené jednotky (IAP, prodeje) |
| proceeds_usd | výdělek po poplatcích (přepočet kurzem dne) |

Další tabulky: `qr_scans` (date, campaign, os, country, scans), `first_open` (date, app_id, platform, campaign, count), `collector_runs` (log běhů, chyby), `fx_rates`.

## 5. QR attribution

Žádný obchod nedá přesné „kolik lidí přišlo z QR u Chřestýše". Skládá se to ze tří vrstev:

1. **Vlastní shortlink `olin.now/q/<místo>`** (Go endpoint). Spočítá sken (datum, místo, OS, hrubá země; bez IP, bez cookies) a přesměruje podle OS na správný obchod s parametry níže. Tiskne se jen tento dynamický QR → cíl lze kdykoli přesměrovat bez přetisku. Dává trychtýř skeny → page views → instalace.
2. **iOS:** campaign link `?pt=<provider_id>&ct=<místo>&mt=8` (App Analytics → Campaigns). Pro klíčová místa vlastní **Custom Product Page** s vlastní URL a vlastní konverzí.
3. **Android:** `&referrer=utm_source%3Dqr%26utm_campaign%3D<místo>` + **Install Referrer API** v appce. Při prvním spuštění přečte `utm_campaign` a pošle anonymní ping `{app, platform, campaign}` na backend (tabulka `first_open`).

Pokrytí: Android přesně (referrer + ping), iOS agregovaně (ct + CPP, malé hodnoty mohou vypadnout kvůli prahům). iOS záloha: porovnání skenů ze shortlinku a nárůstu stažení v Sales reportu ve stejný den/zemi. Evidovat datum vylepení každého QR (`qr_placements`: místo, datum, náklad na tisk) pro výpočet ceny za instalaci.

Pravidlo od teď: každá nová várka vizitek / samolepek / plakátů má QR přes shortlink.

Soukromí: first-open ping je agregát bez identifikátoru; uvést v privacy policy a v App Privacy labelu (Apple) a Data safety (Google).

## 6. Dashboard

- **KPI řada:** impressions, page views, downloads, konverze (downloads / page views), tržby; sparkline a změna proti minulému období.
- **Trychtýř:** skeny QR → page views → instalace → platby.
- **Filtry:** appka, store, země/region, zdroj, kampaň, období; kliknutí = highlight (ostatní řady ztlumit).
- **Tabulka „kde se to vyplatilo":** místo QR, skeny, instalace, konverze, cena za instalaci.
- **Heatmapa** země × appka, **žebříček** appek s trendem, filtr „jen appky v produkci".
- **Alerty** (Discord bot): 0 zobrazení za den, nová recenze, skok crash rate, chyba collectoru.
- Fáze 1: Grafana nebo Metabase nad DB. Fáze 2: vlastní web (např. `olin.now/stats`), vizuální styl dle značky Ananas&Bananas.

## 7. Fáze

1. **Den 1–2:** klíče (Apple API, Google service account), zapnout Play reporty do GCS, naplnit `apps.yaml` seznamem produkčních appek (bundle ID, package name).
2. **Den 3–4:** Go collector: Apple Sales + Analytics Reports, Google GCS CSV; schéma; backfill co API dovolí; denní cron; log běhů.
3. **Den 5:** Grafana/Metabase, první pohled „všechny appky", kontrola součtů proti Connect/Console UI.
4. **Den 6–7:** shortlink služba `olin.now/q/*`, QR kódy pro místa, `ct` a `referrer` parametry, Install Referrer + first-open ping do appek (nejdřív 1–2 pilotní appky).
5. **Potom:** vlastní frontend, Custom Product Pages, Discord digest/alerty, výpočet ceny za instalaci.

## 8. Otevřené otázky

- Seznam appek v produkci (bundle ID / package name) — doplnit do `apps.yaml`.
- Postgres vs. DuckDB (doporučení: Postgres, pokud poběží Grafana/Metabase).
- Měna reportů: sjednotit na USD nebo CZK (OSVČ → CZK pro účetnictví).
- Kam hostovat shortlink (olin.now už existuje) a zda ho řešit i jako počítadlo pro tištěné vizitky.
