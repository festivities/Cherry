# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-06 ~18:00 (Claude Code, main agent; handoff accepted, review of `c501815..5c38a00` done: one spin-theme defect fixed, the rest checked; nothing exported or deployed)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-12-06 ~14:40 → 2026-12-06 ~17:08 (section "From PLAN.md — handoff pair 2026-12-06 ~14:40 → 2026-12-06 ~17:08": Raspberry `/notice/` closed, P6, P2, P3+P4, P5 all implemented and CI green), the one before 2026-12-05 ~05:30 → 2026-12-06 (section "From PLAN.md — handoff pair 2026-12-05 ~05:30 → 2026-12-06": qbe integrated, `cherry-assets export`, qbe assets live in production), the one before 2026-12-05 ~04:20 → 2026-12-05 ~05:18 (VPS 100→140 GB resize reboot, CDN `server.hostnames` + Cloudflare Full (strict)).

### HANDOFF INITIATED — 2026-12-06 ~17:16 host time (Antigravity, main agent → next session for full commit review before export/deploy)

**Resume here.** Read this block, `AGENTS.md` (Policies, Workflow, Production), `DATASET.md` §3–4, and `%TEMP%\opencode\cherry\qbe-diff-20261206\proposals-20261206.md`. Verify `git log -1` (this handoff docs commit), `git status` and that `main` = `origin/main`, then append **HANDOFF ACCEPTED**. No subagent, background job, IDA lease, or device task is active. All per-job `.i64` copies were deleted; the pristine `%TEMP%\opencode\cherry\libgame.so.i64` is untouched. The owner asked this session to do everything as the main agent (no subagents; never delegate review tasks).

**Primary mission for the receiving agent (owner instruction 2026-12-06 17:15):**
**Review all commits pushed in this session (`c501815..5c38a00`) thoroughly before any export or deploy.** Nothing else remains to implement from `proposals-20261206.md` (P6, P2, P3, P4, P5 are all done and CI green). **Do NOT run `cherry-assets export`, touch production VPS, or touch AVD Raspberry until the review is complete and the owner gives explicit go.**

**Commits to review (`git log c501815..5c38a00`, all gate-green locally and CI green on GitHub Actions):**
1. **P6 Small batch** — `ef56014` (`economy: enable qbe P6 features (voices, frames, dyes, spins, TW looks)`) + `1ab37ee` (docs + closed Raspberry `/notice/` in `CONTRACT.md` §10); CI run `47622989042` green:
   - Voice Books for butlers 1, 2, 4–7 (`data/butlers.json`, `internal/economy/butler_voice.go`).
   - 20 Avatar Pic frames (`internal/economy/photozone.go`, 99 → 119; `diary-15` skipped).
   - Circle background 27 (`data/circle.json`, `1940001131`, 30 → 31).
   - 35 new dyes `9512–9546` (`data/dyes.json`, 11 → 46; `9512` bleach, `9523`/`9524` RANDOM, 32 SINGLE).
   - Weekly Lucky/Jackpot Spin theme rotation (`data/spin.json`, `internal/economy/spin.go`, `spinart.go`: Monday 06:00 JST rotation across 33 themes — 24 Lucky + 9 Jackpot — with `Art` fallback).
   - Treasure World per-season looks (`data/treasure.json`, `internal/economy/treasure.go`, `treasure_http.go`: 4 ring-verified `season_master` looks; `skin_1577958258.png` excluded; Season 2 today = Queen's Jewel Box).
   - `internal/testutil/testutil.go`: mounts `robo2015Caches` and `qbeCaches` under `static/photozone/frame/`, `static/cache/`, and `static/tx-tw/`.
2. **P2 Traditional Chinese string table merge** — `1c1de7d` (`feat(tx): merge qbe Traditional Chinese string table in memory for tw clients`) + `8ad1fa2` (docs); CI run `47625313360` green:
   - `cmd/cherry-assets/origin.go`: optional `keyTop` on `origSource`; registers qbe `stringtable/arts_strings.ast` at `static/tx-tw/arts_strings.ast` (unmodified original).
   - `internal/assets/txlang.go` + `store.go`: `Store.SetTxLang(lang, data)`, per-language `update_<lang>.ini` folded into shared `tx` `checkresource2` version, lock-free `atomic.Pointer` serving on `/arts_tx_tw_<v>/arts_strings.ast` and `/img/read/arts_tx_tw_<v>/arts_strings.ast` before `egress.go`, immutable CDN headers + optional gzip; non-overlaid languages keep the exact original MD5.
   - `internal/web/txmerge.go` + `http.go`: `WarmArchive()` merges `static/tx-tw/arts_strings.ast` over 10.1 English `static/tx/arts_strings.ast` in memory via read-only SQLite URIs (`mode=ro&immutable=1`), validating printf specifiers and `<val_txt=...>`/`<img=...>` tags, keeping tw's lone-space row `1419` (`5,978` tw / `597` en fallback = `6,575` rows).
3. **P3 (6 new Squares) + P4 (5 new Garden looks)** — `91de165` (`feat(world): add 6 qbe Squares and 5 original Garden looks (P3+P4)`) + `368cc95` (docs); CI run `47627151445` green:
   - **P3 (`data/squares.json`, `cmd/cherry-assets/main.go`):** +6 Squares (14 → 20): Frozen 2 (`23`/`1911132700`), UNDER THE SEA (`24`/`2007132600`), Marvel (`25`/`2006182700`), 8th Anniversary (`26`/`2011122603`), Lucky 7 Play Party (`12`/`1911112606`), Pepper Square (`13`/`1904292600`); sizes/spawns read from `.mworld` headers; 6 `world/icon/` PNGs added to uploader animation list.
   - **P4 (`data/gardens.json`, `internal/testutil/testutil.go`):** +5 original Gardens (24 → 29; 17 original + 12 generated; zero new generated landscapes): Hello Kitty (`1910161408`/`GULS0000A`), Sanrio Kawaii Lab (`2001151425`/`GULS0000O`), CanCam66 (`2007071722`/`GULS0001P`), Royal VIP Rockstar Meow (`2007101639`/`GULS0001K`), Royal VIP Crystal Goldfish (`2007161731`/`GULS0001Q`); pond `fish`/`moreFish` spots verified on water tiles and all 13 physical yard NPCs verified aligned with Classic meadow.
4. **P5 Circle rooms = original Circle Skin Shop** — `ea11407` (`circle: implement original Circle Skin Shop and Cozy Library default (P5)`) + `5c38a00` (docs); CI run `47631457652` green:
   - `cmd/cherry-assets/origin.go`: added `"circleskin"` to `cacheTrees`.
   - `data/circle.json`: switched default `room` from Cat Hot Spa (`2012221744`) to Cozy Library (`1804191437`, `circle_default.mworld`, 40×40, spawn `(31,23)`) per owner decision; added `skins[]` with all 12 complete qbe Circle rooms (0 missing item art, 1-to-1 matched to `circle_roomskin_*.png` / `circle_roomskin_dp_*.png`; 1 free default + 11 purchasable: 40×40 S = 5,000 Gems, 60×60 M = 10,000 Gems, +50 Circle points).
   - `internal/store/circles.go`: `CircleOwnedSkin`, `Circle.ActiveSkin`, `Circle.OwnedSkins` (`omitempty`, no schema migration), cloned in `CircleBook.Clone()`.
   - `internal/economy/circle.go`, `circle_http.go`, `circle_skin.go`: validation (`checkCircleSkins`), `ReferencedCirclePacks()` lists all 12 `circle/*.mworldpack` packs, `/cherry/circle/<basename>` serves skin PNGs, any Circle member may buy with Gems (`524290` already owned, `524295` shop updated, ledger `circle:skin:<id>:<code>`, credits `GainPoint` to current season), Leader only may apply.
   - `internal/lpn/circle.go`: agent-8 msgids `24–27` → `36–39`, `sc_room_enter_res` f7 `SkinInfo`, `sc_circle_point_refresh_push` (`48`) on buy, `sc_room_respawn_push` (`2`) + `room.resetPositions` / `clearCircleReserves` on apply so everyone in the room reloads cleanly onto the new map's spawn without duplicating avatars.
   - Suggested review focus areas: wire field numbers & protobuf shapes in `internal/lpn/circle.go` vs `libgame.so` (if verifying in IDA, use a per-job copy of `libgame.so.i64`), concurrency/locking in `internal/assets/txlang.go` & `internal/lpn/circle.go` (`skinChange` / `skinBuy` / `relayStart` re-join), `cmd/cherry-assets` export/origin interactions (`keyTop`, `cacheTrees`, `world/icon/`, `ReferencedCirclePacks` / `SetListedPacks`), edge cases on existing circles (empty `ActiveSkin`/`OwnedSkins` transitioning to Cozy Library default, mid-season buyers' `GainPoint`), and `data/*.json` integrity/operator-data rules (`opdata`, hot vs non-hot docs, `published_documents` shadowing on production).

**State.**
- **Production (VPS; main-agent-only; private values only in `/home/cherry/AGENTS.md` and `%LOCALAPPDATA%\Cherry\deploy\vps.md`):** **UNTOUCHED in this session.** Still running **`07e8c9a`** (`cherry.prev` = `24839da`), schema v14, public sign-ups open, with qbe-1 assets live since 2026-12-06 14:11 (547,285 objects + 7 indexes). Rollback folder `/var/lib/cherry/backup-pre-qbe1-20261206/` stays until ~2026-12-13 (ask owner before deleting).
- **Repo:** `main` = `origin/main` = this handoff docs commit. Working tree has ONLY the 11 pre-existing CRLF→LF-only files under `internal/{admin,economy,lpn,store,thumbs}` (stage named paths only). `.opencode/line-play-artifacts` has 11 entries and is git-ignored at `.gitignore:35`.
- **Local dataset state:** `%TEMP%\opencode\cherry\qbe-export-20261206\qbe-1.tar.plan.tsv` is STILL the next `cherry-assets export -base` baseline (= production now). No new export tar has been built yet. R2 is stale and unused (owner: never ask about R2).

**After review completes (ONLY on explicit owner go):**
1. Run one combined `cherry-assets export -base %TEMP%\opencode\cherry\qbe-export-20261206\qbe-1.tar.plan.tsv -tar <new tar>` (exports `static/tx-tw/arts_strings.ast`, 6 Square `world/icon/` PNGs, `static/cache/circleskin/circle_item_image_0/*.png`, and refreshed `cherry/manifest/*.json` indexes).
2. Build `linux/arm64` Cherry, transfer tar + binary via Windows `scp.exe` (private `deploy\vps.md`), extract + MD5-verify new objects, take pre-deploy backup, restart Cherry, verify `/healthz` + logs.
3. **Important deploy check:** inspect `published_documents` in production `cherry.db` — production is known to have `squares.json` v1 published in DB (and check `gardens.json`, `circle.json`, `spin.json`, `dyes.json`, `butlers.json`, `treasure.json`) so none of P3/P4/P5/P6 is shadowed by an older DB-published document.

**Open items carried:**
1. Device check of the 21 completed pets, new items, and post-deploy P2–P6 features (AVD Raspberry signs in aid 10 and ends the owner's iPhone session: ask first).
2. From the 2026-12-05 handoff: optional Cloudflare Purge Everything on the CDN hostname (owner); watch CDN hit ratio, `static_reads`, 429s by Cloudflare addresses, evening CPU, B2 weekly backup (Monday 06:00); max players 1,500; rollback folder cleanup around 2026-12-13 (ask owner first); earlier backlog in HISTORY (2026-12-03 handoff).

### HANDOFF ACCEPTED — 2026-12-06 ~18:00 host time (Claude Code, main agent; review done by the main agent, no subagents)

- **State verified:** read every `.agents` file (HISTORY by its latest handoff pairs, REFERENCE by section). `main` = `origin/main` = `e1f8f4f`; the tree had only the 11 CRLF→LF-only files; `.opencode/line-play-artifacts` has 11 entries, ignored at `.gitignore:35`. CI green on every pushed commit (`47622989042` … `47632459831`). Production, AVD Raspberry and the export were not touched.
- **Review of `c501815..5c38a00`:** one real defect, fixed. Everything else checked out.
  - **Fixed (P6 spins):** the Lucky rotation held a Jackpot background (`resource_467`, title "JACKPOT Animal Club") and the Jackpot rotation a Lucky one (`resource_1689`, title "Lucky Spin"). The two entries now swap places in `data/spin.json`, so counts stay 24/9. Contact sheets of all 33 backgrounds confirm every title now matches its spin. The `_zh`/`_ko` file suffixes are only the cached language: those pictures carry English titles.
  - **Fixed (nit):** a stale "cat hot spa" comment on `economy.CircleRoom`.
  - **Checked, no change:**
    - **Treasure World looks:** the three looked-up boards (`skin_1598508720`, `1555394303`, `1559276716`) match `treasureOriginalRing` tile by tile. `skin_1577958258` really differs, so excluding it was right. Looks 0 and 3 share a board and background and differ only in banners: cosmetic, owner-visible.
    - **P2 (tw table):** the per-language list, the tx version (all languages refetch the list once; only tw downloads), the immutable `/arts_tx_tw_<v>/` route (also on `/img/read/` and the plain port), the read-only `mode=ro&immutable=1` opens (exercised on Linux by the CI synthetic test) and the merge rules (the printf check only ever falls back to English) are all sound.
    - **P5 wire shapes, IDA per-job copy (deleted; pristine `.i64` unchanged):** none of the new messages has required fields (`IsInitialized` = `return 1`), so no frame-drop risk.
      - `SapiSkinShopInfo`: 5, 11, 12, 13 int32; 16 bool; the rest strings.
      - `SapiCircleInven`: 2, 6 int32; the rest strings.
      - Buy request: 1, 2, 4 strings; 3 int32. Buy reply: 1, 2, 4 int32; 3 string.
      - `sc_room_enter_res` f7 = `SkinInfo`.
      - `sc_room_respawn_push`: f1 `npc_list`, f2 int64 revision, f3 map name, f4 `SkinInfo`. Its handler `LP_sc_room_respawn_push` (`0x24e9d0c`) stores f3 and f4's pictures, then posts msg 12699.
      - All of these match what Cherry sends.
    - **Spawns:** all 12 skin rooms and the 6 new Squares match their packs' grid size and `AVATAR_START` exactly (read from the `.mworld` header of each pack).
    - **P5 transactions:** buy goes through `circleTxAid` (circle save + ledger, compensated on failure); `Clone` copies `OwnedSkins`; a re-join keeps the reset spawn, so no avatar is duplicated.
- **Deploy readiness (reference check):** every file the new data names (spin themes, season looks, dye tubes, background 27, 6×44 voices, 20 frames, all Square/Garden/Circle packs, the 5 landscape items) is already in production's plan (`qbe-1.tar.plan.tsv`) except the 31 the next export must carry: 24 `static/cache/circleskin/…` pictures, 6 `animation/world_icon/` Square icons and `static/tx-tw/arts_strings.ast`. **Until that export is applied, this code refuses to start on production**: `verifyCircleData` fails on the embedded `circle.json` skin pictures, and `cmd/cherry` treats an operator-data error as fatal (`opdata` `LoadFrom` → `loadOperatorData` → `Fatalf`). Export and apply first, then deploy the binary.
- **Later, 2026-12-06 ~18:20–21:00: player reports, read-only on production. Optimizations were built, then undone by the owner. Nothing deployed.**
  - **Review fix** `0a1d4b4` pushed, CI green.
  - **Recycle "Network Error" (aid 7386):**
    - All 40 recycles answered 200 in ~2 ms. The player's session and gateway connections drop every 30 s – 2 min, closed by the client with no app restart, and each drop shows up as the error.
    - About 72 players reconnected more than 10 times in hour 17, against 1,218 who connected once. The player runs the newest APK (no `Expect` header).
    - No server cause found. An open lead: the client's 5 s gateway keepalive on high-latency links.
  - **Slow large recycles (aid 5565):**
    - Each 100-item group was ~300 ms on 2026-12-05: one extra round trip on the old APK (`Expect: 100-continue`), not server work. Locally 100 items take 2–7 ms with the database.
    - Groups are a client literal of 100, sent one at a time.
  - **Slow Fashion Shop tabs (aid 3162):** after the qbe import a tab lists every item of its slots: Accessories 15,543 rows (4.6 MB raw, 168 KB gzipped), Dresses 6,032, Hair 4,010, Shoes 3,033. The client parses and deep-copies the whole reply before it shows the tab.
  - **Client research:** `%TEMP%\opencode\cherry\shoplist-20261206\shoplist-spec.md`. The main agent re-checked these points in IDA:
    - every shop and inventory row key is read through plain jsoncpp accessors with no presence check;
    - one copy of the shop item array is unused;
    - the closet reply makes an unused `FastWriter` pass;
    - recycle groups are a literal 100, sent one after the reply of the previous one.
  - **Dress buy refusals:** "already owned" refusals rose from ~250 to ~1,300 an hour after the import. Players are buying heavily (7,701 dress purchases in hour 17); not a fault.
  - **Undone (owner, 2026-12-06 ~21:00: "I don't know what I want yet").** Built and pushed in `ffd9054` (code) and `3c68113` (docs), then reverted to `0a1d4b4`'s code and docs:
    - fashion and inventory rows without default keys;
    - the 500-item recycle limit and `/cherry/v1/info` `limits.recycle_items`;
    - the CONTRACT §10 requests to Raspberry (unused-copy patches A/B, server-sized recycle groups).

    **This session's deployment contains only P2–P6, plus the P6 spin fix `0a1d4b4`.**
  - **Options the owner may come back to:**
    - Fashion Shop: fewer rows per tab (Option 2), or trimming default keys (about a third less client work [I]).
    - Raspberry patch A: about a quarter less work on a shop tab switch [I].
    - Raspberry patch B: a faster Closet and closet-recycle open.
    - Bigger recycle groups: about 3–4× fewer waits, needing a server limit plus a discovery-gated client patch.
    - A server in Asia: Vietnam/Indonesia/Thailand → Singapore ~20–60 ms vs ~180–300 ms to Germany. This cuts recycle time 5–10×, but not the phone-side list work.
    - Active players (7 days, game country): ID 30 %, TH 20 %, CN 11 %, KR 5 %, TW 4 %, US 2.6 %, unset 20 %.
    - No device timing has been run (AVD Raspberry signs in aid 10: ask first).
- **Still open for the deploy (owner's go needed):** the combined export, the binary, the `published_documents` check (`squares.json` v1 on production shadows the six new Squares and their packs) and a device check on AVD Raspberry (ask first). On the device, check the Circle respawn after a skin change (does the client re-send relay start and redraw the others?), the tw table in game language 14, the Square theme 12/13 "Invite Friend" quirk, and one `diary*` frame.

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
