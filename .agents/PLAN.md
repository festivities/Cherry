# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-11-30 ~19:50 (Antigravity, main agent; handoff after commits `97cf4d1`, `6909a14`, `9115208` and live disconnect triage. Production still runs `52f5a50` / schema v13. Before that ~17:20: deploy of `02b60da`/`52f5a50`; ~16:00: full staleness revision of the `.agents` files moved to HISTORY "Docs revision 2026-11-30").

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-11-30 ~17:20 → ~17:30 (section "From PLAN.md — handoff pair 2026-11-30 ~17:20 → 2026-11-30 ~17:30"), the one before 2026-11-30 ~16:00 (section "Handoff pair 2026-11-30 ~16:00").

### HANDOFF INITIATED — 2026-11-30 ~19:50 host time (Antigravity, main agent → next session without context)

**Immediate Focus (user instruction 2026-11-30 ~19:49):**
1. **FIRST — Review all changes made in this session (`97cf4d1`, `6909a14`, `9115208`).** Reviews are **main-agent-only** (never delegate). Inspect the full diffs (`git show 97cf4d1`, `git show 6909a14`, `git show 9115208`), check wire formats/client expectations, lock ordering (`AccountsMu` → `lastIPMu`, `squareRooms`/`party`/`circle` locks), edge cases, schema v14 migration safety, privacy/security (exact IP only on `/players/{id}`, truncated `/24`/`/48` everywhere else incl. `country.is`), and test coverage. Fix any issues found and keep the gate green.
2. **THEN — Address the `systemd-journald` rate-limiting / log volume issue on `cherry.service`.**
   - **Observed on production (2026-11-30 ~19:23–19:44):** `systemd-journald` is repeatedly logging `Suppressed 1,000–3,800 messages from cherry.service` every 30 s under peak load (currently no `LogRateLimit*` override in `/etc/systemd/system/cherry.service`, so it hits journald's default `10,000` messages / `30 s`).
   - **Measured 2-minute breakdown (~40,000 lines / 2 min, ~10,000–13,500 lines / 30 s):**
     - **53%** (`~21,000`) — `REQ #...` HTTP access logs (~450 B/line because every request prints full headers; mostly routine `200`s: `/v4/profile/*`, `/v4/coin/balance`, `/v4/dailybonus/today`, `/v4/admob/0`, `/v4/badge/infos/`, `/v4/quest/labor/status`, `/v4/avatar/*`).
     - **29%** (`~11,500`) — `OBS :10000` raw gateway transport debug lines: `OBS :10000 data` (~7,300 = 17.5%, duplicates domain logs), `OBS :10000 direct` + `direct-reply` (~3,000 = 7.0%, duplicates `cherry: tlup event`), handshake hex dumps `OBS :10000 hello` / `open-control` / `SESSION banner` / `SESSION hello` (~1,100 = 2.8%).
     - **18%** (`~7,000`) — domain events (`SQUARE action` 1.7%, `cherry: tlup` 1.7%, `SQUARE chat` 1.4%, `garden-quest list` 1.2%, `SQUARE move` 1.0%, etc.).
   - **Proposed two-part fix (confirm scope with the owner before editing / touching production):**
     - (a) **In Cherry:** drop redundant per-frame transport debug lines in `internal/lpn/observer.go` & `transport.go` (`OBS :10000 data`, `direct`, `direct-reply`, `hello`, `open-control`, `SESSION banner`, `hello`) while preserving all lifecycle/error/limit lines (`connect`, `disconnect`, `bind`, `join`, `leave`, `read err=`, `protocol error`, `frame-limit`, `frame-flood`, `refused`); ask the owner whether to also compact routine `200` `REQ #` header dumps (keeping full headers on `4xx`/`5xx` and auth routes) and quiet `SQUARE action`/`move`.
     - (b) **On the Oracle host (only on owner go, alongside next deploy):** add per-unit `LogRateLimitIntervalSec=30s` and `LogRateLimitBurst=30000` to `/etc/systemd/system/cherry.service` (never edit global `journald.conf`).

**State.**
- **Repo:** `main` is at this docs commit directly on top of **`9115208`** (pushed; local gate green at `9115208` — `gofmt`, `go vet`, `linux/arm64` build+vet, `go test -race`, `CHERRY_TEST_NO_ARCHIVE=1 go test`; check `gh run list --limit 3` for CI). `.opencode/line-play-artifacts` verified intact (10 entries, git-ignored at `.gitignore:35`).
- **Production:** STILL runs **`52f5a50`** (deployed 2026-11-30 17:12; `cherry.prev` = `3cf3ff6`; **schema v13**; `healthz` ok; `MemoryHigh=10G` / `MemoryMax=12G`; `cherry.conn_refused=0`, `frame_floods=0`, `frames_dropped=0`, ~780 live connections). **Public sign-ups are open** — never deploy, restart, or touch `cherry.db` without explicit owner approval.
- **CRITICAL SCHEMA WARNING FOR NEXT DEPLOY:** `9115208` bumps SQLite to **schema v14** (`player_ips` table + `geo_countries.network` column — one-way migration). Before any deploy including `9115208`, **MUST** stop `cherry` cleanly (restart banner) and copy `cherry.db`, `cherry.db-wal`, `cherry.db-shm` to a dated `backup-pre-<commit>-<date>` folder in `/var/lib/cherry` per AGENTS "Workflow → Production deploy".

**What the outgoing session did (2026-11-30 ~17:30 → ~19:50; committed & pushed, NOT deployed):**
1. **`97cf4d1` — Disconnect spot reservations (3 min TTL):** Square, Room Party, and Circle Rooms reserve a disconnected player's spot/room for 3 minutes (owner choice: 2–3 min) unless cleanly left or administratively closed (`CloseAid`); verified native client resume prompt behavior across all three (`REFERENCE.md` updated; `internal/lpn/reserve_test.go`).
2. **`6909a14` — Stale profile picture OID fallback:** when `/lineplay/pr/<aid>_<ts>` misses on disk, Cherry resolves `<aid>` and serves the live avatar's current profile picture instead of 404 (deleted avatars and avatars with no current picture remain 404; `REFERENCE.md` updated; `internal/web/profileimage_test.go`).
3. **`9115208` — Staff panel Avatar Code search + `/players/{id}` Avatar Code, Last connected IP & Last signed-in Country (schema v14):**
   - Bijective $O(1)$ inverse `store.IDForAvatarCode` (case- and hyphen-insensitive) wired into `/players`, global `/search`, `/deleted-avatars`, and `/reports`.
   - Schema v14 `player_ips` stores each account's **full exact last connected IP** (owner choice, 2026-11-30) on `createSession`/`checkSession` and LPN session/gateway bind, flushed every 5 min and on shutdown, displayed on `/players/{id}` (`Online now` and `country.is` stay truncated to `/24`/`/48`).
   - Schema v14 `geo_countries.network` refreshes IP-derived countries when a player connects from a different `/24`/`/48` network; `/players/{id}` shows **Avatar code**, **Last connected IP** (`—` until next sign-in/connection), and **Last signed-in country**. `AGENTS.md` updated.
4. **Investigated two players reporting periodic kicks (`aid=5565`, `aid=14645`):** read-only production log/DB check + `libgame.so` keepalive verification (`SessionInvoker::parseConfigure` `0x1b3b67c`, `NaSessionManager::processPacket` `0x1c3dd30`, `LPN::LPNEventPostee::Handle` `0x2a0c060`). Ruled out Cherry (zero kicks/5xx/429/frame-limits/stalls; keepalives exact; `14645` held 54 min and 58+ min sessions). Simultaneous client-side FIN/RST on both `:10000` and `:10123` followed 3–7 s later by cold app boot indicates Android app crash / `lmkd` OOM. Owner agreed to leave it alone.

**First action for the next session:**
1. Read AGENTS, this handoff block, and verify `.opencode/line-play-artifacts` (10 entries, git-ignored at `.gitignore:35`) + `gh run list --limit 3`.
2. Append **HANDOFF ACCEPTED** below.
3. **Immediately review `97cf4d1`, `6909a14`, and `9115208` in full** (main-agent-only) and report findings/fixes to the owner.
4. **Then go over the `systemd-journald` rate-limiting / log volume issue** above with the owner and implement the approved log-trimming (and unit override when deploying on owner go).

**Open backlog (after the review + journald log issue; ask the owner what comes next):**
1. Deploy batch (`97cf4d1` + `6909a14` + `9115208` + any review/log-trim fixes) — **only on owner go**, with mandatory pre-v14 `cherry.db*` backup!
2. Device checks on AVD Raspberry (the owner's aid 10 — ask first; it ends the owner's iPhone session): Square disconnect reservation prompt, Footprints List Heart animates, profile popup after a heart, big shop tab loads fast, Square player list default background, stale profile picture fallback; plus earlier list (Diary share, mirrored furniture facings, profile Circle card, News Heart button, Square invite into nearly full room).
3. Pet hearts (TLUP event 13, `target_pet`) are never counted ([I], ~680 events/day) — unasked, owner decision.
4. Guestbook freeze ("Get-Boot"): waiting for reporter's details (Avatar Code/name, platform/build, freeze point).
5. Raspberry follow-ups (owner relays): whisper `EndWhisperChat` recursion patch and map-load timeout (CONTRACT §10, 2026-11-30).
6. Carried: Garden follow-ups (refund 99 buyers of 10 hidden incomplete decor items?; wire `POST /v4/inven/recycle/garden`); device check of 12 lake fish spots; LINE Stadium soccer super shots; goalkeeper NPC (deferred); seasonal winter Squares device check; Circle crash re-measure after `1ab9bc2`; volunteer `/items` name promotion; R2 Class B / OCI outbound watch.

**User instructions and decisions in force:**
- Deploy only on an explicit owner go per batch; commits of verified work may be made and pushed without asking (memory `autonomous-commits`).
- The owner's game memory outranks research. Reviews and Oracle host work are main-agent-only; when the owner asks for a main-agent-only session, use no subagents at all.
- Memory limits are the owner's (`MemoryHigh` stays above `GOMEMLIMIT`). Everything earlier stays (HISTORY handoffs): restart banner on every restart, never SIGKILL, banner ≤ 34 characters, optional staff reasons, hearts 30/day + quest at 20 + 24 h per-target cooldown, `egress.json` ON, never print banned words, Cloudflare costs first, never write private host values (domains, ports, addresses, Discord ids, player IPs) into tracked files, goalkeeper deferred, `squares.json` v1 live.
- Staff `/players/{id}` records & shows full exact last connected IP (`player_ips`, schema v14); `Online now` and `country.is` stay truncated to `/24`/`/48` (owner, 2026-11-30).

**Practical notes:**
- Verify protobuf wire types against `MergePartialFromCodedStream` and JSON reply shapes against the native parser in IDA (per-job copy of the pristine `.i64`; close without saving; delete the copy).
- Host ops: `privileged-command` is single-line only; **never write private host values, Discord IDs, or player IPs into tracked files or responses**. Read `/home/cherry/AGENTS.md` on the host before any host op and add a log line there after any host change.
- `cherry-deploy` may report "healthz not answering" (exit 4) because its probe runs before the ~20 s startup ends: recheck after 20 s before considering `--rollback`. Wait for the deploy unit with `timeout 110 sh -c "while systemctl is-active -q cherry-deploy-<c>; do sleep 3; done"`.
- Gate before any commit, push or deploy: `gofmt -l cmd internal data`, `go vet ./...`, `GOOS=linux GOARCH=arm64 CGO_ENABLED=0` `go build ./...` + `go vet ./...`, `go test -race -count=1 -timeout 550s ./...`, `CHERRY_TEST_NO_ARCHIVE=1 go test -count=1 -timeout 550s ./...`. Bash heredocs with long text break on this host: write scripts with the file tool.

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
