# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-06 ~21:50 (Claude Code, main agent; handoff initiated: P2–P6 deployed as `7739142`, optimizations undone, VPS move under consideration)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-12-06 ~17:16 → 2026-12-06 ~18:00 (section "From PLAN.md — handoff pair 2026-12-06 ~17:16 → 2026-12-06 ~18:00": P2–P6 review with the spin fix, player reports, optimizations built and undone, P2–P6 deployed as `7739142`), the one before 2026-12-06 ~14:40 → 2026-12-06 ~17:08 (section "From PLAN.md — handoff pair 2026-12-06 ~14:40 → 2026-12-06 ~17:08": Raspberry `/notice/` closed, P6, P2, P3+P4, P5 all implemented and CI green), the one before 2026-12-05 ~05:30 → 2026-12-06 (section "From PLAN.md — handoff pair 2026-12-05 ~05:30 → 2026-12-06": qbe integrated, `cherry-assets export`, qbe assets live in production), the one before 2026-12-05 ~04:20 → 2026-12-05 ~05:18 (VPS 100→140 GB resize reboot, CDN `server.hostnames` + Cloudflare Full (strict)).

### HANDOFF INITIATED — 2026-12-06 ~21:50 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production), CONTRACT.md §10 (newest entries) and Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only). Then verify `git log -1` (this docs commit), `git status` and that `main` = `origin/main`, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active. Every per-job `.i64` copy is deleted; the pristine `%TEMP%\opencode\cherry\libgame.so.i64` is unchanged (896,663,562 B).
- The owner allowed subagent delegation from 2026-12-06 evening. The global rules apply: reviews and production work stay with the main agent.
- The previous pair (the P2–P6 review, the player reports, the undone optimizations) is in HISTORY: "From PLAN.md — handoff pair 2026-12-06 ~17:16 → 2026-12-06 ~18:00".

**State.**
- **Production (VPS in Germany; main-agent-only; private values in `/home/cherry/AGENTS.md` and `%LOCALAPPDATA%\Cherry\deploy\vps.md`):** runs **`7739142`** since 2026-12-06 21:41 (`cherry.prev` = `07e8c9a`; `cherry-deploy --rollback` needs nothing else). Schema v14, public sign-ups open.
  - **Code:** identical to `0a1d4b4`, i.e. P2–P6 plus the review's spin theme fix:
    - P2: the Traditional Chinese table merged in memory for `tw` clients;
    - P3: 6 new Squares;
    - P4: 5 new Garden looks;
    - P5: Circle Skin Shop with Cozy Library as the default room;
    - P6: Voice Book for all 7 butlers, 20 frames, background 27, 35 dyes, weekly spin themes, Treasure World looks.
  - **Deploy steps (owner's go, 2026-12-06 ~21:10):**
    - manual B2 backup `weekly/cherry-20261206-132103Z.db.zst`;
    - asset export applied first: 115 new files (6 Square icons, 108 `static/cache/circleskin`, `static/tx-tw/arts_strings.ast`) plus `animation.json`;
    - `squares.json` **v2** published through the loopback admin (the owner's v1 with the 11-29 winter windows, plus the six new Squares);
    - then the binary.
  - **Checks:**
    - restart banner to 750 sessions (0 failed), listening after ~30 s;
    - at start: `squares.json loaded from database v2`, `tw arts_strings.ast merged (6575 rows: 5978 tw, 597 en fallback)`, no document rejected;
    - the whole bucket passes `md5sum -c` (547,400 files, no extra);
    - first minutes: 0 5xx/429/panics/frame limits, `checkSession` all 200;
    - over HTTPS: `update_tw.ini` names the merged table (MD5 `679AA0D1…`, 458,752 B) while `update_en.ini` keeps the original `1492F278…`; skin pictures and Square icons are served; players entered UNDER THE SEA and Marvel Square.
  - **Rollback folders** (delete both around **2026-12-13**, ask the owner first): `/var/lib/cherry/backup-pre-p2p6-20261206/` (`rollback.sh`: removes the 115 added files, restores `animation.json`) and `backup-pre-qbe1-20261206/`.
- **Repo:**
  - `main` pushed; CI green through `7739142`. Today's code commits:
    - `0a1d4b4` (spin fix);
    - `ffd9054` (optimizations), reverted by `7739142` on the owner's word ("I don't know what I want yet");
    - `3c68113` / `7739142` (docs).
  - **Working tree:** only the 11 pre-existing CRLF→LF files under `internal/{admin,economy,lpn,store,thumbs}`. Stage named paths only.
- **Local dataset:** the next `cherry-assets export -base` is `%TEMP%\opencode\cherry\p2p6-export-20261206\p2p6.tar.plan.tsv` (= production now). The stage/apply/rollback scripts are in `%TEMP%\opencode\cherry\p2p6-deploy-20261206\`.

**Open items (ask the owner what comes first):**
1. **Device check on AVD Raspberry.** It signs in aid 10 and ends the owner's iPhone session: ask first. Check:
   - the Circle respawn after a skin change (does the client re-send relay start and redraw the others?);
   - the tw table in game language 14 (Traditional Chinese);
   - the Square theme 12/13 "Invite Friend" quirk;
   - one `diary*` Avatar Pic frame;
   - the 21 completed pets.
2. **Player reports (2026-12-06), owner undecided.** Findings and options are in HISTORY (previous pair, "Later, 2026-12-06 ~18:20–21:00"); the client research is in `%TEMP%\opencode\cherry\shoplist-20261206\shoplist-spec.md`.
   - **Slow Fashion Shop tabs:** the client parses and copies lists of up to 15,543 rows. Options: fewer rows per tab, trimmed rows, Raspberry patch A.
   - **Slow large recycles:** 100-item groups, one round trip each to Germany. Options: bigger groups, a server in Asia.
   - **Recycle "Network Error" (aid 7386):** client-side connection drops; no server cause found.
   - Build nothing until the owner decides.
3. **Possible move to an Asian VPS (owner considering, not decided):** AMD EPYC, 6 cores instead of 8, 30 TB/month instead of 40. Measured on the current host 2026-12-06:
   - **CPU:** average 15–16 % of 8 cores (~1.3 cores busy), worst 10-minute peak 30 % (~2.4 cores). That is ~21 % average and ~40 % peak on 6 cores.
   - **Outbound traffic:** ~312 GB/day = ~9.4 TB/month, inflated by today's asset update downloads.
   - **Players (7 days, game country):** ID 30 %, TH 20 %, CN 11 %, KR 5 %, TW 4 %, US 2.6 %, unset 20 %. Singapore likely suits them best (ID/TH ~20–60 ms vs ~180–300 ms to Germany).
   - **Before deciding, ask:** RAM (today ~10 GiB limit for Cherry; the host has 16 GB), disk (today 21 GB used of 135 GB), location, and network quality to Indonesia/Thailand.
   - **A move means:** a rehearsal on a snapshot, the bucket copy plus `md5sum -c`, the certificate tree, the session secret, a DNS repoint of the game, staff and CDN-origin hostnames, and a few minutes of downtime. The Germany move took 2 min 26 s (HISTORY "handoff pair 2026-12-03 ~01:40 → 2026-12-04"). Clients need no new APK: the hostnames are baked in.
4. **Carried:**
   - optional Cloudflare Purge Everything on the CDN hostname (owner);
   - watch the CDN hit ratio, `static_reads`, 429s by Cloudflare addresses, evening CPU, the B2 weekly backup (Monday 06:00);
   - max players 1,500;
   - the earlier backlog in HISTORY (2026-12-03 handoff).

**Practical notes:**
- **VPS work:** main-agent-only, as root through its MCP tools:
  - single-line commands only;
  - send files with Windows `scp.exe` (recipe in private `vps.md`);
  - long jobs via `systemd-run`;
  - publish a document through the loopback admin `/admin/docs/<name>` (draft → validate → publish; a non-hot document applies at the next restart);
  - leave no scratch files behind;
  - add a log line in the host notes after every change.
- **Never feed Python a heredoc in Git Bash** (it hangs waiting on stdin): write the script with the file tool and run it by path.
- **Restoring a file from git:** `git show <rev>:<path> > <path>` keeps LF; `git checkout` would write CRLF here (core.autocrlf).

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
