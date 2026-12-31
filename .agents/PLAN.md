# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-31 ~20:30 (Claude Code, main agent; HANDOFF ACCEPTED, code review of `2cdcf96`..`15cea70` done and its findings fixed; live as `b92db51` since 20:26)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### HANDOFF INITIATED — 2026-12-31 ~19:50 host time (Antigravity, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production, code map), the table "State of the requests" in CONTRACT.md §10 and anything newer in Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only; nothing new since 2026-12-07). Asset work: DATASET.md too. Then verify `git log -n 6 --oneline`, `git status`, `main` = `origin/main`, CI green, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active.
- The previous pair is in HISTORY: "handoff pair 2026-12-30 ~20:05 → 2026-12-31 ~19:50".

**HANDOFF ACCEPTED — 2026-12-31 ~20:00 (Claude Code, main agent; the owner asked for everything in the main agent).** State verified as described: tree, CI green, production on `fd197fd`. The review below is done; findings and what became of them:
- **Blocker for the event, not a code fault:** production has its own published `squares.json` (v2 of 2026-12-06) without the LINE City season, and it wins over the embedded file. **A deploy alone shows no countdown.** v2 differs from the repo only in windows of 29 and 30 November, so take it out before the deploy: roll `squares.json` back twice (v2 → v1 → nothing published; staff Documents, or loopback `POST /admin/docs/squares.json/rollback`). Nothing changes until the restart, and one deploy is then enough. `squares.json`, `prices.json` and `gacha.json` are not hot.
- **Fixed, countdown timer:** it ran late by the player's map load, so fireworks were cut or missed; the clock is sent again (REFERENCE "LINE City New Year countdown").
- **Fixed, countdown screen lock:** a player without a matching billboard timer (`countdown.json` switched on or its target changed while they were in the room), or one who joined in the last seconds, could have been left with a locked screen.
- **Fixed, staff mail:** 2,017 accounts without an avatar counted as human for `CU*` items; they get no clothing now.
- **No fault found:** `exclude` (every shop list, deals, gifts, wish lists, Model House, dye bases, buys; the Remodeling Shop, exchange offices, spins and gacha have lists of their own), Unique IPs, the season rules, room reuse, the wire fields (checked in IDA).
- **Rollback to `fd197fd` is safe:** a published `prices.json` with `exclude` or a `squares.json` with a LINE City season is refused by it, logged, and the embedded file is used for that one document; `countdown.json` is unknown to it and ignored. The server starts in every case.
- **Players must restart the app once** after the deploy to get the new map (until then LINE City answers "Square map file not found."). A Broadcast that fits the 34 characters: `LINE City event: restart your app!`
- **Live since 20:26 as `b92db51`** (owner's go 20:22; `squares.json` un-published first). Not device-tested. Of about 1,040 Square enters between 20:00 and 20:24, 747 went to LINE Café, 233 to LINE Park and 28 to LINE City.

**IMMEDIATE FOCUS FOR THE HANDOFF AGENT (owner instruction 2026-12-31; done, see above):**
- **Review ALL code changes made in this session (`2cdcf96`, `bbc97d7`, `e6d925a`, `15cea70`) thoroughly before any deploy.** Nothing from this session has been deployed to production yet (`fd197fd` is still live). Do NOT deploy without explicit owner approval after review.
- **Time sensitivity:** today is New Year's Eve (`2026-12-31`, host time `+08`). Tokyo (`+9`) hits midnight at `23:00` host time, Taipei (`+8`) at `00:00`, Bangkok (`+7`) at `01:00`, New York (`-5`) at `13:00` on `2027-01-01`. Also `calendars.json`'s `newyear` season (`01-01`–`01-14`) starts at `05:00` host time (`06:00` JST) on `2027-01-01` (Day 3 `CUSH003E1`, Day 7 `CAAE00AJ5`).

**What this session did (4 feature commits on `main`, pushed, all local gate checks green — NOT deployed, NOT device-tested):**
1. **`2cdcf96` — 1:1 LINE City New Year countdown event** (`data/countdown.json`, `data/embed.go`, `data/squares.json`, `internal/lpn/square_countdown.go`, `internal/lpn/square_countdown_test.go`, `internal/lpn/squares.go`, `internal/lpn/squares_test.go`, `internal/lpn/square.go`, `internal/lpn/square_invite.go`, `internal/lpn/square_test.go`, `cmd/cherry/documents_test.go`):
   - Static RE of `libgame.so` (v10.1.0.0) recovered the original Tellus countdown protocol: `1912269000.mworldpack` (160×160, spawn `(93,80)` — already in production's bucket), billboard `122003358`, `TellusEventID = 1` in `rc_room_enter_res`, 4 hardcoded client timezones (`+9` Tokyo, `+8` Taipei, `+7` Bangkok, `-5` New York), `fx_happynewyear.ogg` voice countdown from 10, fireworks, and flashing "Happy New Year!" board.
   - Added hot operator document `data/countdown.json` (34th document; `enabled`, `maps`, `countdown_hours`, `lead_sec`, `firework_sec`, `override_target_utc`) and `newyear` season (`12-27`–`01-05`) on LINE City (theme 8) in `data/squares.json`.
   - **Review checklist:**
     - Verify every protobuf wire field and msgid (`rc_room_enter_res`, Tellus event pushes, billboard NPC/state) against `libgame.so` (`NaSquareScene` / `NaTellusCountdown*`) and `REFERENCE.md` "Square".
     - Check `squares.json` season handling for LINE City theme 8 (`newyear` `12-27`–`01-05` vs `winter` `12-01`–`01-31` — how `squares.go` prioritizes/validates seasons, `verifySquares`, room reuse across season switch).
     - Check `square_countdown.go` goroutine lifecycle, locking order (`r.mu` vs `defaultSquares.mu`), room teardown/cleanup on empty room / secret room close, `countdownNow` clock isolation, hot-reload behavior when `countdown.json` is published live, and timezone/UTC edge cases around midnight and year wrap (`12-31` → `01-01`).
2. **`bbc97d7` — Operator `exclude` list in `data/prices.json`** (`data/prices.json`, `internal/economy/shop.go`, `internal/economy/season.go`, `internal/economy/deals.go`, `internal/economy/minipet.go`, `internal/economy/shop_exclude_test.go`):
   - Added optional `"exclude": []` to `data/prices.json` (matching `data/gacha.json`, nothing hardcoded) so operators can hide/block specific item codes via Staff Panel → Documents.
   - **Review checklist:**
     - Confirm every shop listing, buy path, daily deal, seasonal limited shop, gift shop, and minipet shop/buy path respects `exclude` (and check whether `giftshop.go` / `shopmemo.go` `shopKey` / `ItemPrice` / sell-back / Closet are properly handled — note excluded items should still be ownable/wearable/sellable if already owned, and `shopmemo.go` must invalidate cleanly when `prices.json` changes).
     - Also check validation in `checkPrices` (duplicates, malformed codes, casing, whitespace).
   - **Event hat research (answered to owner, not hardcoded):** `"Event Count Down Festival Hat"` `CUAH004J8` (`225405876`) has exact animal counterpart **`CAAH004UZ`** (`235406299`) — byte-identical `dp.png` and sparkle PNGs, both complete in production's bucket. Owner plans to add both to `prices.json` `"exclude"` and `gacha.json` `"exclude"` via Documents and send them via Staff Mail.
3. **`e6d925a` — Automatic species filtering on Staff Mail** (`internal/economy/staffmail.go`, `internal/economy/mailbox.go`, `internal/admin/mail.go`, `internal/admin/mail_test.go`):
   - `CU*` broadcasts target human avatars only, `CA*` broadcasts target animal avatars only, neutral items (furniture/pets) target all accounts; single-player cross-species sends are refused with `400`; Review and `/mail/sent` display `"Every human account"` / `"Every animal account"`. Applies to both Staff Panel `/mail` and loopback `/admin/mail`.
   - **Review checklist:**
     - Check behavior for `aid == "0"` accounts or unset `Gender` (whether `CU*`/`CA*` broadcasts skip or include them, and whether Review's count matches Send's exact recipient filter!).
     - Check idempotency (`send_id`), `ExpectedCount` guard, audit detail / `/mail/sent` labels, and loopback `/admin/mail` error responses.
4. **`15cea70` — Staff Panel `/online` "Unique IPs" card** (`internal/admin/online.go`, `internal/admin/templates/online.html`, `internal/admin/insights_test.go`):
   - Added a **Unique IPs** card right next to **Players online** on `/online` to see distinct IPs amid alt/helper AFK inflation. Counts canonical full IPs from `p.LastIP` (already in memory from `store/playerip.go`, covering both app and Strawberry web players), falling back to `row.Remote` only when `p.LastIP == ""`, and noting `(N without an IP)` if any online player has neither. Per-row **Network** stays masked to `/24`/`/48`; zero full IPs ever rendered on `/online`.
   - **Review checklist:**
     - Verify `onlineAt` deduplication, `p.LastIP` vs `row.Remote` fallback edge cases (e.g. mixed full IP vs masked fallback when an account lacks `LastIP`), `UnknownIPs` wording, template CSP/HTML hygiene, and no full IP leakage.

**Investigations & owner decisions from 2026-12-31 (do not re-litigate):**
- **"In own Room" / "In Room Edit" on `/online`:** verified impossible to track accurately on the stock client (one-shot HTTP GETs with no exit event; Garden LPN agent 10 stays open underneath My Room; Back from Room Edit without saving sends zero traffic). Reported to owner. *(Treasure World agent 9 has a live tunnel if ever wanted later.)*
- **Automatic item grants audit:** verified zero automatic scheduled mail drops and zero hardcoded reward items; all reward items live in `data/*.json` Documents (`calendars.json`, `starter.json`, `dressup.json`, `gardens.json`, `remodel.json`, `pets.json`, `treasure.json`, `spin.json`, `exchange.json`, `racing_exchange.json`, `atelier.json`).
- **Online players showing `Unknown` country on `/online`:** checked read-only on production (`cherry.db` + `cherry-20261231-19.log`, zero changes, no scratch files left). Pipeline is healthy (0 `country.is` errors, 0 empty/bridge IPs in 24h, all active accounts >6m old resolved); `Unknown` rows are only newly created avatars/alts `< 5 min` old or returning pre-2026-11-30 accounts waiting for the 5-minute `country.is` tick (`Unique IPs` reads `p.LastIP` immediately from memory and is unaffected). Owner decision: **keep as-is**.

**State.**
- **Production:** running **`b92db51`** since 2026-12-31 20:26, schema v16, public sign-ups open. Never deploy, restart or touch the database without the owner's go.
- **Rollback (once deployed):** no schema or config change in `2cdcf96`..`15cea70` (`data/countdown.json` is additive, `prices.json` `exclude` is optional/additive); `cherry-deploy --rollback` returns cleanly to `fd197fd` (unless an operator publishes `countdown.json` or `prices.json` `exclude` — checked: `fd197fd` refuses or ignores those documents one by one and starts with its embedded files, see HANDOFF ACCEPTED).
- **A player says "my items are gone / why did I get Gems?":** the species refund of 2026-12-29 (`68ef59c`): items of the other species were removed and paid back in Gems (`species:refund:<n>` in the ledger on `/players/{id}`); gifts were removed at 0 Gems.
- **Repo:** `main` = `origin/main` (commits `2cdcf96`, `bbc97d7`, `e6d925a`, `15cea70` + this docs commit), local gate 100% green (`gofmt`, `go vet`, Linux arm64 build+vet, `go test -race -p 4 -count=1 ./...`, `CHERRY_TEST_NO_ARCHIVE=1 go test -p 4 -count=1 ./...`), CI running/green on GitHub Actions. 9 pre-existing CRLF-dirty files under `internal/{admin,economy,lpn,store,thumbs}` remain untouched: stage named paths only.
- **Backups:** the next weekly B2 run is Monday 2027-01-04.
- **Asset export base:** AGENTS "Production", last line.

**Next:**
0. **Code review of `2cdcf96`, `bbc97d7`, `e6d925a`, `15cea70` (PRIMARY TASK):**
   - Inspect every commit diff (`git show 2cdcf96`, `git show bbc97d7`, `git show e6d925a`, `git show 15cea70`) against the review checklists above (including checking whether `fd197fd` would reject a published `prices.json` containing `"exclude"` on rollback!).
   - Fix any bugs/edge cases found, run the full gate, commit/push, and report review findings to the owner before asking for deploy approval.
1. **Carried monitoring from 2026-12-30 (`fd197fd` / `8124751` / `1b313ec`):**
   - Watch `sar -u` (`%idle` > 20, `%steal` < 10 once UniHost lifts the automatic fair-use CPU limit) and watch for any `/v4/` lock stalls or the first post-`8124751` Delete Avatar ≥ 3 days old (`deleted_chat` on staff page).
   - No phone has confirmed `68ef59c`, `35f4833`, `d31e6fe`, `fadd76f` (new MENU), `5440664`, `56036b2`, or `6fc452e` yet.
2. **Deferred by the owner, do not start unasked:** (a) **Fashionistas Unite!** itself (REFERENCE "Home menu"); (b) the 64 original landscapes that are not offered (REFERENCE "Garden landscapes"); (c) decor thumbnails `composeRoomDP` (`thumbs/dpimage.go`); (d) pushes to a closed app (REFERENCE "Notifications"); (e) `miaw-recordings-20240517` (leave alone; for something else later, owner 2026-12-28).
3. **Offered, not decided:** the strip of round event icons (`eventIconList`); animal clothes for Boss Coin office / Ride Point shop / spins / Atelier; minimum avatar size for fitted Guestbook pictures (`a22fc98`).
4. **News & `calendars.json`:** `newyear` season (`01-01`–`01-14`) starts tomorrow at 06:00 JST (`05:00` host time); `winter` runs to `01-05`.
5. **`PUT setting/sound/<true|false>` has no route** (404): not reported by a player.

**Closed by the owner. Do not bring these up; the facts are only for a player report or a question:**
- **No Hearts for Diary profile pictures; Guestbook "Write Back" stays as-is** (owner, 2026-12-29; REFERENCE "Diary profile pictures", "Guestbook Write Back and Reply").
- **Kept Guestbook outfits:** older entries follow the current outfit; do not backfill them.
- **Slow shops after the Froggie items:** only if a player reports it (kept ready since `1b313ec`).
- **Selling incomplete items: refused.** The importer's rules stay, the dye mask rule included (DATASET.md §3).
- **An automated third-party service** (hosted on Vercel, User-Agent `LINEPLAY/…`) creates and deletes avatars to send Hearts and polls News. Leave it out of statistics (`X-Vercel-Id`).
- **The image filter's switch to "Block"** (2026-12-08). "Wait for an answer" stays at 5 s.
- **Raspberry's build `708346a`** (no more endless spinner in Fashion Shop and Room Edit).
- **Geo-country lookup 5-minute delay:** keep as-is (owner, 2026-12-31).

**Open items (ask the owner what comes first, after the code review / deploy):**
1. **Connection limits:** measure evening per-IP established counts (`ss -Htn state established`, masked) before proposing a lower cap than 2,048.
2. **Not device-tested, live:** changes from 2026-12-27..2026-12-30 (plus `2cdcf96`..`15cea70` once deployed).
3. **Uploads failing:** check per-player picture storage quota (100 MiB; deleting to Recycle Bin frees nothing until permanently purged).
4. **The host's CPU limit:** automatic fair-use cap; owner does not want to write to UniHost again for now.
5. **Copies on the host to delete, ask the owner first:** `backup-pre-p2p6-20261206/`, `backup-pre-qbe1-20261206/`, `backup-pre-froggie-20261227/` (140 MB, due ~2027-01-03), `backup-pre-e62a32a-20261208/` (3.2 GB), `backup-pre-68ef59c-20261229/` (5.2 GB).
6. **Dyeable garments the server does not know:** `dyeFlagged` (`internal/economy/dye.go`, fixed list of 52 from 2026-11-23).
7. **Froggie leftovers:** 1,973 incomplete ids left out; unused banners.
8. **Device check of 2026-12-06 features on AVD Raspberry** (ask first: signs in aid 10 and ends owner's iPhone session).
9. **A pet's owner gets a banner for a heart but no News row** (`PET_HEART_RECEIVE`).
10. **Carried:** Recycle Bin Restore button / guestbook entries; 2026-12-06 player reports; earlier backlog in HISTORY (2026-12-03 handoff).

**Practical notes:**
- **VPS work:** main-agent-only (AGENTS "Production deploy"). Job logs and scratch files go to `/home/cherry/logs/` and only the ones you made are deleted afterwards. Mask player addresses (`grep -v " REQ "` + `sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/IP/g'`). Never `zgrep` across 24h of gzipped logs (times out); read current hour or small `python3 -I` scripts with `sudo -u cherry nice -n 19`.
- **A change to a kept shop value** (`economy/shopmemo.go`): a test that edits an operator file in place must call `dropShopMemo()`.
- **Never run a bare `python -` or feed Python a heredoc in Git Bash** (it hangs): write scripts with the file tool and run by path with `</dev/null`.
- **The whole gate:** `go test -race -p 4 -count=1 -timeout 550s ./...` + `CHERRY_TEST_NO_ARCHIVE=1 go test -p 4 -count=1 -timeout 550s ./...` (use `-p 4` on Windows to avoid ephemeral port exhaustion in `internal/assets`).
- **CI takes 4–8 minutes:** watch with `gh run list --limit 1` / `gh run watch <id> --exit-status`.
- **Restoring a file from git:** `git show <rev>:<path> > <path>` keeps LF; `git checkout` writes CRLF here (`core.autocrlf`).
- **Keep commit and push in separate calls.**
- **Date-driven features** (`calendars.json`, `squares.json`, `countdown.json`) can switch without a deploy: compare start/end windows first when something changes on a date boundary.
- **A question about the client:** copy the pristine `libgame.so.i64` to `lib\arm64-v8a\libgame-<job>.i64`, inspect via IDA, close, delete the copy.

## Status (revised 2026-12-27)

Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there). Open checks and open work are in the handoff block above and in the Roadmap below. The per-feature verification table (2026-10-05 → 2026-11-28) is in HISTORY "Docs revision 2026-11-30".

## Roadmap

Roadmap items 1–5, 7 and 8 are done (HISTORY "Docs revision 2026-11-30"; the MENU features of item 7 in "Docs revision 2026-12-27"). The decisions from them that still bind live in AGENTS and REFERENCE.

**Still open, none of it asked for at the moment:**
- **Gacha odds page:** the client opens LINE's host in a WebView, which rejects the self-signed certificate. Raspberry would have to send it to the operator's hostname (CONTRACT §5).
- **Video uploads** in the Diary.
- **Butlers:** Book Chat and intimacy (deferred by the user, 2026-11-07).
- **Racing** is parked (user, 2026-10-27): the original map is in no archive (REFERENCE "Garden").
- **Event currency** of the Boss Coin exchange office.
- **Closet:** equipped faces report `invenSeq:"0"` on a save (no visible effect known).
- **Windows client port.**

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
