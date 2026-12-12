# STORE_PLAN.md — Store hygiene & ASO pro celý katalog v jednom kroku

Handoff pro Director session. Cíl: v jednom koordinovaném průchodu dotáhnout všechny produkční appky na App Store i Google Play na stejnou úroveň — kompletní listing, lokalizace, assets, store programy, in-app review prompt a attribution pro QR kódy. Nic z toho nevyžaduje nové featury v appkách; jde o metadata, obchodní nastavení a pár drobných kódových změn společných pro všechny Flutter projekty.

Datum vzniku: 10. 11. 2026. Výchozí čísla (Apple 30 dní / Play 28 dní) viz sekce 1.

---

## 0. Pravidla pro koordinátora

- Jedna sub-session = jedna appka pro „per-app“ úkoly (sekce 4). Společné věci (sekce 3) dělá jedna sub-session jednou a výsledek se replikuje.
- Všechno, co jde udělat přes API/fastlane, dělej přes API/fastlane, ne ručně v konzolích. Ruční kroky jsou vyjmenované v sekci 6 a jsou pro Olina.
- Nepublikuj nic na store bez explicitního OK — připrav, nech v draftu/review stavu, reportuj.
- Před změnou listingu ulož současný stav (export metadata) do `store/<app>/backup-<date>/`.
- Výstup každé sub-session: aktualizovaný řádek v matici v sekci 7 + krátký log.

---

## 1. Výchozí stav (10. 11. 2026)

### App Store (Trends, 9. 10. – 8. 11.)
- Celkem 118 app units, +436 % vs. předchozí období; 6 IAP transakcí. Trend jasně rostoucí posledních ~10 dní.
- Posledních 7 dní (2.–8. 11.): 58 units, +107 % WoW.
  - Mirror Booth: Face Symmetry — 27 (+69 %), 1 IAP „Art“
  - Puff: Squishy Relaxing Game — 12 (z 1)
  - SwypeKids: Objevuj svět písmen — 12 (+200 %)
  - Lexify: Language Flashcards — 3
  - Pohádkomat: Tatínku, vyprávěj — 2
  - Kirian: Space Shooter Arcade — 1
- Území (7 dní): Evropa 27, USA+Kanada 12, Asie 10, LatAm 6, Afrika/ME/Indie 3 → ~55 % stažení mimo Evropu, listing je přitom primárně EN/CS.
- Stavy: Mirror Booth 2.4.1 Ready for Review, Kirian 2.10.6, SwypeKids 2.17.3, Toonfork 1.0 Waiting for Review.

### Google Play (28 dní, org účet Ol1n, 8 appek v produkci)
- Kirian — 28 akvizic / 10 aktivních zařízení (retence ~35 %)
- Poesie Simona Clinae — 12 / 10
- Lexify — 8 / 6
- Puff — 4 / 5
- Pohádkomat — 3 / 2
- SwypeKids — bez dat (0)
- Kačeny: Duck Shooter — nové, bez dat
- MirrorBooth — nové, bez dat
- Tržby: 0 CZK všude.
- Koncepty: Toonfork (probíhá kontrola), Běhánek.
- **Povinná akce: deklarovat status obchodníka do února 2027** (banner na domovské stránce konzole). Jinak hrozí odstranění profilu i appek.

### Diagnóza
1. iOS dělá 2–3× víc stažení než Android, přestože Android má větší trh → Play listingy jsou slabé (klíčová slova, screenshoty, lokalizace) a chybí Play-specifické programy.
2. Konverze do platby je nízká (6 IAP / 118 units na iOS, 0 na Play) → lidé pravděpodobně nabídku nevidí, nebo není jasná. Dlouhodobé řešení je Ol1n Pass (PASS_PLAN.md), krátkodobě aspoň viditelný upsell a správně nastavené IAP na Play.
3. Katalog není symetrický (Poesie jen Play, Kačeny jen Play, Toonfork čeká na obou) → každá jednoplatformová appka zahazuje půlku QR publika.
4. Hodnocení: ~0 recenzí → vyhledávání nás nepreferuje. Chybí in-app review prompt.
5. QR attribution se neměří (ANALYTICS_PLAN.md) — stores na to mají zadarmo Custom Product Pages / Custom Store Listings.

---

## 2. Cílový stav („definition of done“)

Pro každou produkční appku na obou platformách:
- [ ] Listing v EN, CS, DE, ES, PT-BR, JA (dětské/kreativní appky: + FR, IT, KO, ZH-Hans). Název/podtitul/popis/klíčová slova/what's new.
- [ ] 6–8 screenshotů s textovým headline (ne holé obrazovky), ve všech povinných rozměrech; iPad kde appka běží na iPadu.
- [ ] Preview video 15–30 s na App Store, promo video na Play (YouTube link).
- [ ] Ikona + feature graphic (Play 1024×500) v jednotném „Ananas&Bananas“ stylu, s jasnou kategorií (dítě / hra / kreativní nástroj).
- [ ] In-app review prompt na správném místě (společný balíček, sekce 3.2).
- [ ] Privacy nutrition label (Apple) a Data safety (Play) konzistentní s realitou: no tracking, no ads — a to samé napsané i v popisu („bez reklam, bez sledování“).
- [ ] IAP/Pass produkty založené a aktivní na obou platformách se stejnými ID.
- [ ] Attribution: 1 Custom Product Page (Apple) + 1 Custom Store Listing (Play) per fyzické místo s QR (U Chřestýše, škola, hospoda…), URL evidované v `store/attribution.csv`.
- [ ] Přihlášeno do relevantních programů (sekce 5).
- [ ] Appka existuje na OBOU platformách (nebo je zaznamenáno rozhodnutí proč ne).

---

## 3. Společná infrastruktura (udělat jednou)

### 3.1 Repo `store-ops` (fastlane + metadata jako kód)
- Jeden repo (nebo složka v monorepu) `store-ops/` s fastlane `deliver` (iOS) a `supply` (Android) konfigurací pro každou appku: `store-ops/apps/<bundle>/metadata/{ios,android}/<locale>/...`.
- Skript `scripts/pull-all.sh` stáhne aktuální metadata ze všech appek (backup + výchozí bod pro překlad).
- Skript `scripts/push-all.sh --dry-run` pro replikaci změn. Push do produkce jen po OK.
- Credentials: App Store Connect API key + Play service account JSON mimo repo (env / 1Password). Director je nikdy nezapisuje do souborů v repu.
- Volitelně: `screenshots/` generované přes `flutter_driver`/`integration_test` + `fastlane frameit`-like overlay (vlastní skript na headline texty), aby šly screenshoty přegenerovat pro každou lokalizaci.

### 3.2 Dart package `ol1n_store_kit` (sdílený jako cute_kid_fonts)
- `requestReviewIfAppropriate(trigger)` nad `in_app_review` s pravidly: ≥ 2. spuštění, ≥ 1 „happy moment“ (dohraný level / uložený obrázek / dočtená pohádka), max 1× za 60 dní, nikdy po chybě.
- `StoreLinks` — správný odkaz na vlastní listing + na Ol1n Pass + na „další appky od Ol1n“ (deep link na developer page), aby byl cross-sell mezi appkami jednotný.
- `UpsellCard` widget — jednotná, nenásilná nabídka IAP/Pass, která se zobrazí po happy momentu, s textem „bez reklam, bez sledování, jedna platba“.
- Attribution: čtení `install referrer` (Play) a `App Store campaign token` (Apple), uložení lokálně + odeslání do metrik endpointu z ANALYTICS_PLAN.md (pokud existuje; jinak jen lokální log, aby bylo co připojit později).

### 3.3 Překladová pipeline
- Zdroj: EN + CS texty v `metadata/`. Překlad do ostatních jazyků přes lokální LLM stack (Spark) + prompt se store-specifickými limity (Apple: název 30, podtitul 30, klíčová slova 100 znaků; Play: název 30, krátký popis 80, dlouhý 4000). Výstup validovat skriptem na délky.
- Klíčová slova pro Apple nedělat překladem, ale per-locale výběrem (nástroj: jednoduchý skript, který vezme kandidáty a odstraní duplicity s názvem/podtitulem — ty Apple ignoruje).

### 3.4 Asset pipeline
- Jeden ComfyUI workflow na feature graphic / ikonu / pozadí screenshotů ve stylu Ananas&Bananas; výstupy per appka v `store-ops/apps/<bundle>/assets/`.
- Preview video: 15–30 s screen recording + jednoduchý titulek, render skriptem (ffmpeg), formáty dle Apple spec (portrét 886×1920 / landscape), pro Play upload na YouTube kanál @OlíVořechovský a link do listingu.

---

## 4. Per-app úkoly (jedna sub-session na appku)

Pořadí podle dopadu: Mirror Booth → SwypeKids → Puff → Kirian → Lexify → Pohádkomat → Poesie → Kačeny → Toonfork (až projde review).

Pro každou appku sub-session:
1. `pull` metadata obou storů, zálohovat.
2. Audit proti sekci 2 → vyplnit řádek v matici (sekce 7).
3. Doplnit chybějící lokalizace (3.3), screenshoty s headline (3.1/3.4), video.
4. Integrovat `ol1n_store_kit` (3.2): review prompt na konkrétní happy moment, upsell card, attribution. Bump verze, build na TestFlight / internal testing. **Nepushovat do produkce.**
5. Zkontrolovat IAP: existuje na obou platformách, stejné product ID, cena odpovídá, Play produkt je „Active“ (nulové tržby na Play mohou být i tím, že produkty nejsou aktivní nebo appka neumí Play Billing).
6. Vytvořit attribution stránky (CPP / Custom listing) pro místa z `store/attribution.csv`.
7. Zapsat, do jakých programů appka patří (sekce 5) a připravit podklady (text nominace, screenshoty).

### Specifika
- **Mirror Booth** — nejsilnější iOS tahoun, jediný s IAP. Priorita: upsell card u uložení obrázku, review prompt tamtéž, CPP pro „party/hospoda“ kontext. Na Play nová → kompletní listing od nuly + Play Billing ověřit.
- **SwypeKids** — na Play 0 akvizic přes 28 dní při 12/týden na iOS → Play listing je zlomený (klíčová slova / kategorie / věkové hodnocení?). Zkontrolovat, že je v kategorii Vzdělávání, Designed for Families / „Schváleno učiteli“ přihláška, lokalizace. Family Sharing u IAP.
- **Puff** — organický růst na iOS bez marketingu → ASO zabírá. Replikovat styl listingu na Play. Game Center / Play Games leaderboardy (už možná jsou?).
- **Kirian** — nejlepší na Play, slabý na iOS. Porovnat listingy, zjistit proč. Retence 35 % → achievements + leaderboard, review prompt po dohraném levelu.
- **Lexify** — Teacher Approved kandidát, lokalizace jsou tu klíčové (jazyková appka s EN-only listingem je nesmysl).
- **Pohádkomat** — CZ-first produkt; listing primárně CS, EN sekundárně; Family Sharing; In-App Event „Vánoční pohádky“ (sekce 5).
- **Poesie** — pouze Play. Rozhodnout: publikovat na iOS (nízká práce, Flutter) nebo zapsat jako Android-only.
- **Kačeny** — pouze Play, nové. iOS build + submit; In-App Event / LiveOps na launch.
- **Toonfork** — čeká na review na obou. Připravit listing teď, aby po schválení už bylo hotovo.
- **Běhánek** — koncept, mimo tento plán.

---

## 5. Store programy a featuring (zdarma, jen čas)

### Apple
- **Custom Product Pages** — per QR místo; URL s `?ppid=` → `store/attribution.csv`.
- **In-App Events** — Pohádkomat (Vánoce), Kirian/Kačeny/Puff (nový obsah, challenge), Mirror Booth (party sezóna). Eventy se objevují ve vyhledávání a na Today.
- **Offer Codes** — promo pro QR kampaně (např. „U Chřestýše: Pass -30 %“).
- **Family Sharing** zapnout u všech IAP dětských appek.
- **Featuring nomination** (App Store Connect → Featuring) — jedna nominace za celý katalog „indie ad-free kids & creative apps from Prague“, plus per-app u sezónních eventů. Připravit text EN + screenshoty.
- **Game Center** u her (achievements/leaderboards zvyšují návrat).

### Google Play
- **Store listing experiments** — A/B ikona + první 2 screenshoty u Kirian, Puff, SwypeKids (největší provoz).
- **Custom store listings** navázané na UTM — zrcadlo CPP pro attribution.
- **Schváleno učiteli (Teacher Approved)** — SwypeKids, Lexify, Pohádkomat. Přihláška přes konzoli, je v menu Programy.
- **Designed for Families** u dětských appek (zkontrolovat, že jsou zařazené a splňují politiky).
- **LiveOps / promotional content** — launch Kačeny, sezónní content.
- **Play Games Services** — achievements/leaderboards u her.
- **Play Pass** — přihlásit katalog (ad-free, bez trackingu = přesně jejich profil).
- **Pre-registration** pro příští appky (Běhánek, Hajánek…), ať se sbírá publikum ještě před vydáním.

---

## 6. Ruční kroky pro Olina (nejde přes API / vyžadují jeho identitu)

1. **Deklarovat status obchodníka v Play Console** (termín únor 2027, udělat hned).
2. Vytvořit App Store Connect API key (role App Manager) a Play service account s právy na listing + IAP; předat Directorovi přes env, ne přes repo.
3. Schválit Custom Product Pages a Custom store listings (jdou přes API/konzoli, ale Apple CPP vyžaduje review — submit dělá Olin po kontrole).
4. Odeslat Featuring nomination, Teacher Approved a Play Pass přihlášky (formuláře vázané na účet).
5. Potvrdit cenovou politiku IAP před aktivací na Play (viz PASS_PLAN.md — jestli zakládat jednotlivé IAP, nebo rovnou Pass).
6. Natočit / schválit preview videa (pipeline je připraví, finální OK dává on).
7. Rozhodnout: Poesie na iOS ano/ne; Kačeny na iOS ano/ne.
8. Finální „push to production“ každé appky.

---

## 7. Matice stavu (sub-session vyplňuje)

| Appka | iOS listing locales | Play listing locales | Screenshoty+headline | Video | Review prompt | IAP obě platformy | CPP / Custom listing | Programy | Druhá platforma |
|---|---|---|---|---|---|---|---|---|---|
| Mirror Booth | | | | | | iOS ano / Play ? | | | obě |
| SwypeKids | | | | | | | | TA, DfF | obě |
| Puff | | | | | | | | GC/PGS | obě |
| Kirian | | | | | | | | GC/PGS | obě |
| Lexify | | | | | | | | TA | obě |
| Pohádkomat | | | | | | | | TA, DfF, IAE | obě |
| Poesie | — | | | | | | | | jen Play → rozhodnout |
| Kačeny | — | | | | | | | PGS, LiveOps | jen Play → rozhodnout |
| Toonfork | review | review | | | | | | | obě (čeká) |

TA = Teacher Approved, DfF = Designed for Families, GC = Game Center, PGS = Play Games Services, IAE = In-App Event.

---

## 8. Fáze a pořadí

**Fáze A — základ (1 sub-session, ~1 den):** repo `store-ops`, pull všech metadat, backup, `ol1n_store_kit` skeleton, překladová a asset pipeline. Olin mezitím dělá body 6.1 a 6.2.

**Fáze B — paralelní per-app průchod (9 sub-sessions, lze paralelně):** sekce 4. Každá končí buildem na TestFlight / internal track a vyplněným řádkem matice.

**Fáze C — programy a attribution (1 sub-session):** sekce 5 — založit CPP / custom listings, připravit nominace, eventy, experimenty. Předat Olinovi k odeslání (6.3–6.4).

**Fáze D — release vlna:** po Olinově OK `push-all.sh` metadata + release buildů, v pořadí dle dopadu (sekce 4). Jeden den, ne všechny appky najednou (review fronty, možnost rollbacku).

**Fáze E — měření (napojit na ANALYTICS_PLAN.md):** 14 dní po release porovnat per app: units/akvizice, konverze listing→install (Apple App Analytics „Conversion Rate“, Play „Store listing conversion“), IAP, recenze, attribution per QR místo. Z toho další iterace A/B experimentů.

---

## 9. Metriky úspěchu (30 dní po fázi D)

- Play akvizice ≥ iOS units (dnes ~1:2.5).
- SwypeKids na Play > 0 → cíl ≥ 20 / 28 dní.
- Průměrné hodnocení viditelné (≥ 5 recenzí) u top 4 appek na obou storech.
- IAP konverze ≥ 5 % z nových instalací na iOS, > 0 na Play.
- Každá produkční appka na obou platformách nebo zdokumentované rozhodnutí.
- Attribution: aspoň 3 QR místa s měřitelným počtem instalací.

---

## 10. Související plány
- PASS_PLAN.md — Ol1n Pass (jednotný IAP napříč katalogem); `ol1n_store_kit.UpsellCard` má na Pass navazovat.
- ANALYTICS_PLAN.md — denní dashboard a QR attribution; sekce 3.2 a 5 mu dodávají data.
- CUTEKIDFONTS_PLAN.md — vzor, jak sdílet Dart balíček mezi appkami (stejně udělat `ol1n_store_kit`).
- DISCORD_BOT_PLAN.md — notifikace o store releasech, hodit tam i výsledky fáze E.
