# ROADMAP — StoreMetrics

Go kolektor denních metrik appek (App Store, Google Play, Steam, RevenueCat, weby, vyhledávače) do Postgresu + příjemce telemetrie + MCP konektor.

Rozdíl mezi plánem a skutečným stavem k **31. 12. 2026**, ověřeno proti hlavní větvi repa. Co z repa ověřit nejde, je označené „neověřeno“.

## Stav

- Stav: aktivní
- Poslední commit 2026-12-30

## Zbývá

- [ ] Store hygiene pro celý katalog: listingy v 6+ jazycích, screenshoty, preview video, ikony a feature graphic, privacy label/Data safety, IAP/Pass produkty, symetrie iOS/Android (`Prompts/00-STORE_PLAN.md` §2, 10 nezaškrtnutých bodů definice hotovo; hotovost per appka neověřena)
- [ ] Povinně deklarovat status obchodníka v Google Play do února 2027 (`Prompts/00-STORE_PLAN.md`; neověřeno, zda už je splněno)
- [ ] QR attribution: shortlink služba `olin.now/q/*`, Custom Product Pages/Store Listings, Install Referrer (`Prompts/01-ANALYTICS_PLAN.md` §„Fáze“, bod 4; telemetrie `campaign` v `app_open` už je hotová, shortlink neověřen)
- [ ] „Potom“: vlastní frontend, Discord digest/alerty, cena za instalaci (`Prompts/01-ANALYTICS_PLAN.md`)
- [ ] Otevřené otázky: měna reportů USD vs CZK, hosting shortlinku (`Prompts/01-ANALYTICS_PLAN.md` §8; Postgres je zvolen)
- [ ] Průběžně: přidávat nové appky do `apps.yaml` (naposled Rajón, #28)

## Údržba

Po milníku odškrtni hotové, doplň nové a oprav datum. Podrobnosti patří do plánů, tady je jen výtah.
