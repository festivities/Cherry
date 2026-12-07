# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-07 ~13:00 (Claude Code, main agent; handoff accepted: the Germany VPS wiped, a shop/recycle report investigated, production in East Asia still `7739142`)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-12-06 ~21:50 → 2026-12-07 ~00:40 (section "From PLAN.md — handoff pair 2026-12-06 ~21:50 → 2026-12-07 ~00:40": P2–P6 live, a first-launch report, the VPS move under consideration), the one before 2026-12-06 ~17:16 → 2026-12-06 ~18:00 (section "From PLAN.md — handoff pair 2026-12-06 ~17:16 → 2026-12-06 ~18:00": P2–P6 review with the spin fix, player reports, optimizations built and undone, P2–P6 deployed as `7739142`), the one before 2026-12-06 ~14:40 → 2026-12-06 ~17:08 (section "From PLAN.md — handoff pair 2026-12-06 ~14:40 → 2026-12-06 ~17:08": Raspberry `/notice/` closed, P6, P2, P3+P4, P5 all implemented and CI green), the one before 2026-12-05 ~05:30 → 2026-12-06 (section "From PLAN.md — handoff pair 2026-12-05 ~05:30 → 2026-12-06": qbe integrated, `cherry-assets export`, qbe assets live in production), the one before 2026-12-05 ~04:20 → 2026-12-05 ~05:18 (VPS 100→140 GB resize reboot, CDN `server.hostnames` + Cloudflare Full (strict)).

### HANDOFF INITIATED — 2026-12-07 ~07:15 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production), CONTRACT.md §10 (newest entries) and Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only). Then verify `git log -1` (this docs commit), `git status` and that `main` = `origin/main`, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active.
- The previous pair is in HISTORY: "From PLAN.md — handoff pair 2026-12-06 ~21:50 → 2026-12-07 ~00:40".

**What this session did: production moved from the VPS in Germany to a VPS in East Asia (owner's order and go; main agent only).**
- **Host:** 6 shared vCPU (first-generation EPYC), 16 GB RAM, 200 GB SSD, 30 TB/month, Ubuntu 24.04. Provider, address, names and ports only in the private notes: `/home/cherry/AGENTS.md` on the host and `%LOCALAPPDATA%\Cherry\deploy\vps.md`.
- **Identical to before:** commit `7739142` (rebuilt on the new host: bit-identical binary), `cherry.json`, secrets, certificate tree, Owner Settings (in the database), hostnames, ports. Changed in the unit: `GOMAXPROCS` 8 → 6 and the bandwidth label 40 → 30 TB. The memory limits stay (`GOMEMLIMIT=10GiB`, `MemoryHigh=13G`, `MemoryMax=14G`, 10× CPU and IO weight: the owner's 80–90 %).
- **Before the cutover:**
  - every one of the 547,400 bucket files checked by SHA-256, no extra file;
  - rehearsal on a live snapshot, loopback only: `integrity_check` ok, the same 57 start-up data lines, 930 GETs compared with production with 0 differences;
  - `certbot renew --dry-run` ok; the five ports reachable from outside; a B2 backup at 06:13.
- **Cutover 06:35:36 → 06:37:04 (down 1 min 28 s):** banner, clean stop, 38,084 state files (database, pictures, config) matched by SHA-256 before the start, `quick_check` ok, schema 14. No progress was lost, although the owner had announced a possible loss.
- **DNS:** the owner repointed the game and staff names at once and the CDN name at ~06:38. Until ~06:38:49 files missing from Cloudflare's cache answered 521.
- **Watched until 07:10 (33 min, quiet hour, ~290 players):**
  - 0 5xx, 429, panics, frame limits, refused connections or dropped frames; `NRestarts 0`;
  - CPU ~10 % busy plus ~5 % steal; Cherry at 3.6 GB including page cache; 14 of 14,197 saves over 100 ms, the slowest 158 ms;
  - `checkSession` 400×200 and 8×404, as after the ordinary restarts of 2026-12-06 (8 and 10 in the same span); sign-ins at their usual level;
  - at 07:09 a few connections from one mobile network still reached the old VPS: a resolver that ignores the 1-minute TTL. Those players cannot connect until it refreshes.
- **After the cutover:** a B2 backup from the new host (181 s, ok); SSH made key-only (owner); the temporary transfer user, key and scripts removed on both hosts. The owner played on their phone and called it stable.

**State.**
- **Production:** `7739142`, `cherry.prev` = `07e8c9a`, schema v14, public sign-ups open. Never deploy, restart or touch the database without the owner's go.
- **The Germany VPS is the frozen rollback:** Cherry stopped, its unit disabled plus a drop-in that skips any start, backup timer off, data untouched. Players now play on the new host, so going back would first need the new host's `cherry.db` and pictures copied over.
- **Rollback folders of the 2026-12-06 updates** moved along (`/var/lib/cherry/backup-pre-p2p6-20261206/`, `backup-pre-qbe1-20261206/`): delete around **2026-12-13**, ask the owner first.
- **Repo:** docs-only commit. The working tree keeps the 11 pre-existing CRLF→LF files under `internal/{admin,economy,lpn,store,thumbs}`: stage named paths only.
- **Local dataset:** the next `cherry-assets export -base` is still `%TEMP%\opencode\cherry\p2p6-export-20261206\p2p6.tar.plan.tsv` (= production).

**Open items (ask the owner what comes first):**
1. **Watch the new host in the evening** (`sar -u`, steal included; the cores are shared). Go's own benchmarks ran 1.2× (JSON, gzip) to 1.4× (RSA handshakes) slower per core than on the old VPS. Its evening peaks were ~22 % of 8 cores, so ~40 % of these 6 is expected [I]. Also watch `save_ns_max`, `frames_dropped`, 429s and the weekly B2 backup (next: Monday 2026-12-14 06:00).
2. **Decommission the Germany VPS** once the owner confirms. Remove Cherry's units, scripts, user, data, logs, certbot tree (local files only, revoke nothing: the new host uses the same account) and firewall rule.
3. **Cloudflare (owner, optional):** the TTL of the two DNS-only names back to Auto; Purge Everything on the CDN name. Proven stale there: `dp.png` of dress 225409162, cached before the 2026-12-06 asset update replaced it (both hosts hold the new file).
4. **Player reports of 2026-12-06 (owner undecided; build nothing until they decide).** The move shortens every round trip for players in Asia, so ask whether large recycles are still slow before choosing an option. Slow Fashion Shop tabs are phone-side list work and stay as they are. Details in HISTORY: the previous pair, and "handoff pair 2026-12-06 ~17:16 → 2026-12-06 ~18:00".
5. **Device check on AVD Raspberry.** It signs in aid 10 and ends the owner's iPhone session: ask first. Check:
   - the Circle respawn after a skin change (does the client re-send relay start and redraw the others?);
   - the tw table in game language 14 (Traditional Chinese);
   - the Square theme 12/13 "Invite Friend" quirk;
   - one `diary*` Avatar Pic frame;
   - the 21 completed pets.
6. **Carried:** max players 1,500; the earlier backlog in HISTORY (2026-12-03 handoff).

**Practical notes:**
- **VPS work:** main-agent-only, through the new host's own MCP tools:
  - other light services may share the host (owner, 2026-12-07): keep Cherry's files in Cherry's own places, nothing in `/root`; job logs go to `/home/cherry/logs/`;
  - single-line commands only; upload a script for anything longer and delete it afterwards;
  - long jobs via `systemd-run`;
  - publish a document through the loopback admin `/admin/docs/<name>` (draft → validate → publish; a non-hot document applies at the next restart);
  - add a log line in the host notes after every change.
- **Host-to-host copies:** one ssh stream is slow at ~250 ms, so use about ten parallel `tar | zstd | ssh` streams (the whole bucket took 78 s). `sort` order differs between the hosts' locales: use `LC_ALL=C` before comparing manifests.
- **Content types:** Go takes them from the host's MIME table, so a host needs `shared-mime-info` to label `.xml` as production always has.
- **Never feed Python a heredoc in Git Bash** (it hangs waiting on stdin): write the script with the file tool and run it by path.
- **Restoring a file from git:** `git show <rev>:<path> > <path>` keeps LF; `git checkout` would write CRLF here (core.autocrlf).

### HANDOFF ACCEPTED — 2026-12-07 ~12:50 host time (Claude Code, main agent)

- **Loaded:** AGENTS, PLAN, CONTRACT and DATASET in full; HISTORY by its two latest pairs; REFERENCE and TESTING by outline (read the section before feature work or a tester brief). `main` = `origin/main` = `67f8c3b`, CI green; the tree has only the 11 CRLF→LF files. Raspberry has no open request to Cherry.
- **Open item 2 is done: the Germany VPS is wiped of Cherry (owner's go, 12:41).** There is no rollback host any more; a recovery now starts from the B2 backup.
  - **Checked first:** secrets, certificate tree, config and scripts had the same SHA-256 on the new host; the bucket and the rollback folders had the same file counts; the last B2 backup (06:39, from the new host) ended ok; all three names answered from the new host.
  - **Removed:** units, scripts, user, data, cache, logs, certbot with its local files (nothing revoked), rclone, the firewall rule, the network tuning file, and Cherry's lines in the syslog and the journal (they held player addresses). Keys and secrets were overwritten before deletion, and the freed blocks trimmed.
  - **Left:** the plain Ubuntu system with SSH. Only login records in `auth.log` and the system's own backup copies of the user list still name the old users. The owner can cancel the plan.
- **Open item 3 is done:** the owner set the TTLs back to Auto (300 s seen) and purged the CDN hostname only (~12:46); the CDN now serves the current `dp.png` of dress 225409162.
- **Production at 12:42 (6 h after the cutover, ~540 session connections):** `7739142`, healthz ok, `NRestarts 0`; 0 5xx, panics, frame limits, refused connections and gameplay 429s (17 sign-in 429s).
  - **CPU steal is rising with the day:** ~5 % at 08:00, ~10 % at 10:00, 10–13.5 % at noon, on top of ~22 % of Cherry's own use. The 40 % evening estimate did not include steal, so watch `sar -u` from 20:00 to 23:00 (open item 1).
  - **Saves:** 308 of 272,586 took over 100 ms (0.11 %), the slowest 394 ms (158 ms at 07:10).

- **Player report, 2026-12-07 ("recycling or buying in the shop doesn't load, endless loop, neither works"): reporter not found, two server gaps found (logs read-only, 2026-12-05 00:00 to 12-07 12:55) and fixed on the owner's go the same day: `7a37812` (gap 1) and `aa7d027` (gap 2), gate green, NOT deployed, NOT device-tested.**
  - **The reporter:** their Discord identity signed in once on 2026-11-29 and has no avatar, so they play under another Discord login. Needs their Avatar Code or in-game name.
  - **Gap 1, a dead login leaves the game hanging (fits the report; not proven to be this player):**
    - A sign-in on a second device ends the first device's login. `KickAid` can tell the first device only while its session socket is open. If the game is in the background then, it comes back with a dead login and is never told.
    - `handleSessionFrame` (`lpn/transport.go`) answers its `sendInit` as usual although no account holds the key. Then `garden-login` is refused without a reply (`lpn/observer.go`), the client retries every ~6 s, and `purchase/dress/buy` answers 404.
    - Seen: 98 episodes on 86 addresses, 14 of them longer than 2 minutes. The longest case traced (aid 15410, iPhone, after a sign-in on an Android phone): 23:41 to 01:54 with 477 refusals and 11 failed purchases, until an app restart and a new Discord sign-in at ~06:00.
    - Fix (`7a37812`): `sendInit` names the avatar (`sessionId`), so `store.SessionSuperseded` can tell a later sign-in from a Logout or Delete Avatar; only the first gets the 0x1F frame `KickAid` sends. Production 2026-12-06/07: 110 of 133,865 `sendInit`s bound no account, 5 of them within a minute after a Logout or Delete Avatar.
    - **Device check needed (two devices, one account):** A in the background, sign in on B, bring A back: popup 10066 and the login page (static reading could not prove the popup on every screen). Then Logout and Delete Avatar followed by a new sign-in: no popup, no second logout.
  - **Gap 2, Garden recycling** (404 until now, 27 tries in the same period; players left the screen or tried again seconds later, so it was not the endless loop). Built in `aa7d027` (REFERENCE "Sell-back").
    - **Open for the owner:** the payout. 30 Gems for a 30-Cash item today (the existing sell-back rule; the client can only pay Gems). A higher number needs a new `prices.json` key.
    - **Device check needed:** the recycle screen shows 30 for bought and 0 for free items, the Gems are credited, the Edit Garden editor still looks and saves as before with the new price field.
  - **Checked and ruled out as a loop:** the many dress purchases refused with 61009 "already owned" (10,562 on 12-07 until 12:50) are different items at tapping speed.
  - **Large recycles:** one player's 100-item groups followed each other after ~85 ms from the new host (~300 ms per group from Germany on 2026-12-05). One sample.

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
