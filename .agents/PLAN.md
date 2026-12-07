# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-08 ~00:45 (Claude Code, main agent; Recycle Bin, image filter and document publishing for moderators built, not deployed)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-12-07 ~07:15 → 2026-12-07 ~12:50 (section "From PLAN.md — handoff pair 2026-12-07 ~07:15 → 2026-12-07 ~12:50": production in East Asia, the Germany VPS wiped, the shop/recycle report and its two fixes), the one before 2026-12-06 ~21:50 → 2026-12-07 ~00:40 (section "From PLAN.md — handoff pair 2026-12-06 ~21:50 → 2026-12-07 ~00:40": P2–P6 live, a first-launch report, the VPS move under consideration), the one before 2026-12-06 ~17:16 → 2026-12-06 ~18:00 (section "From PLAN.md — handoff pair 2026-12-06 ~17:16 → 2026-12-06 ~18:00": P2–P6 review with the spin fix, player reports, optimizations built and undone, P2–P6 deployed as `7739142`), the one before 2026-12-06 ~14:40 → 2026-12-06 ~17:08 (section "From PLAN.md — handoff pair 2026-12-06 ~14:40 → 2026-12-06 ~17:08": Raspberry `/notice/` closed, P6, P2, P3+P4, P5 all implemented and CI green), the one before 2026-12-05 ~05:30 → 2026-12-06 (section "From PLAN.md — handoff pair 2026-12-05 ~05:30 → 2026-12-06": qbe integrated, `cherry-assets export`, qbe assets live in production), the one before 2026-12-05 ~04:20 → 2026-12-05 ~05:18 (VPS 100→140 GB resize reboot, CDN `server.hostnames` + Cloudflare Full (strict)).

### HANDOFF INITIATED — 2026-12-07 ~15:00 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production), CONTRACT.md §10 (newest entries) and Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only). Then verify `git log -1` (this docs commit), `git status` and that `main` = `origin/main`, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active.
- The previous pair is in HISTORY: "From PLAN.md — handoff pair 2026-12-07 ~07:15 → 2026-12-07 ~12:50" (the move to the current host, the evidence behind both fixes below).

**What this session did.**
- **The Germany VPS is wiped of Cherry** (owner's go, 12:41). There is no rollback host: recovery starts from the weekly B2 backup. DNS TTLs are back to Auto and the CDN hostname was purged (both by the owner).
- **Two fixes are live: `8ae1cdd`, deployed 14:47 on the owner's go** (no schema, config or asset change).
  - **`7a37812`, lost login:** a device that was in the background while its account signed in elsewhere now gets the "used on another device" frame when it reconnects. Before, it hung with refused gateway logins and 404 purchases. Rules: AGENTS code map, identity mode row.
  - **`aa7d027`, Garden recycling:** `inven/recycle/garden` was a 404. Bought landscapes and decor now sell for Gems; free starter items are worth 0 and stay owned. Rules: REFERENCE "Sell-back".
- **Owner decisions, 2026-12-07:**
  - **A 30-Cash Garden item pays 30 Gems.** Closed; the owner was shown 600 and 300 as alternatives.
  - **No device test of the two fixes:** the owner closed it. They are covered by unit tests and static reading only, so a player report about either one is the first device evidence: take it seriously.

**State.**
- **Production:** `8ae1cdd`, `cherry.prev` = `7739142` (`cherry-deploy --rollback` returns to it, nothing else needed), schema v14, public sign-ups open. Never deploy, restart or touch the database without the owner's go.
- **The deploy:** banner to 549 sessions at 14:47:19, listening again 14:47:45 (26 s). Until 14:51: healthz ok, `NRestarts 0`, 0 5xx, 429, panics, frame limits, refused connections or dropped frames; `checkSession` 212×200 and 2×404; 549 session connections again; slowest save 150 ms. Nobody had used either fix yet.
- **Repo:** CI green for `8ae1cdd`; after it only this docs commit. The working tree keeps the 11 pre-existing CRLF→LF files under `internal/{admin,economy,lpn,store,thumbs}`: stage named paths only.
- **Local dataset:** the next `cherry-assets export -base` is still `%TEMP%\opencode\cherry\p2p6-export-20261206\p2p6.tar.plan.tsv` (= production).

**Open items (ask the owner what comes first):**
1. **CPU steal on the host keeps rising:** ~5 % at 08:00, 10–13.5 % at noon, 13.6 % at 14:30, 15 % over 20 s at 14:51 (one 3 s sample: 22 %), with Cherry itself at ~24 % and ~60 % idle. Read `sar -u` for 20:00–23:00. Only the provider can change steal. If the evening runs short of idle time or players report lag, give the owner the numbers for a support ticket or a plan with dedicated cores. Also watch `save_ns_max`, `frames_dropped`, 429s and the B2 backup (next: Monday 2026-12-14 06:00).
2. **The shop/recycle report of 2026-12-07 is not closed.** "Recycling or buying doesn't load, endless loop" fits the lost login, but the reporter was not found in the logs: the Discord identity the owner gave signed in once (2026-11-29) and has no avatar. Needs their Avatar Code or in-game name, and whether it still happens after 14:47.
3. **First real uses of the two fixes (read-only log check, any time):**
   - `SESSION superseded` lines (about 3 an hour expected from the old counts [I]): afterwards the same address should sign in again or go quiet, not repeat `garden-login … refused`. The same aid again and again would mean the client ignores the frame;
   - `inven/recycle/garden`: 200s, and no fast repeats from one player.
4. **Rollback folders of the 2026-12-06 updates** (`/var/lib/cherry/backup-pre-p2p6-20261206/`, `backup-pre-qbe1-20261206/`): delete around **2026-12-13**, ask the owner first.
5. **Player reports of 2026-12-06 (owner undecided; build nothing until they decide).** Large recycles: one player's 100-item groups now follow each other after ~85 ms (~300 ms from Germany; one sample), so ask whether they are still slow. Slow Fashion Shop tabs are phone-side list work and stay as they are. Details in HISTORY, "handoff pair 2026-12-06 ~17:16 → 2026-12-06 ~18:00".
6. **Device check of the P2–P6 features on AVD Raspberry** (not part of the test the owner closed). It signs in aid 10 and ends the owner's iPhone session: ask first. Check:
   - the Circle respawn after a skin change (does the client re-send relay start and redraw the others?);
   - the tw table in game language 14 (Traditional Chinese);
   - the Square theme 12/13 "Invite Friend" quirk;
   - one `diary*` Avatar Pic frame;
   - the 21 completed pets.
7. **Carried:** max players 1,500; the earlier backlog in HISTORY (2026-12-03 handoff).

**Practical notes:**
- **VPS work:** main-agent-only, through the host's own MCP tools (names in the private notes). Read `/home/cherry/AGENTS.md` there first and add a log line after every change:
  - other light services may share the host: keep Cherry's files in Cherry's own places, nothing in `/root`; job logs and scratch go to `/home/cherry/logs/` and are deleted afterwards;
  - single-line commands only; upload a script for anything longer; long jobs via `systemd-run`;
  - **mask player addresses:** `grep -v " REQ "` is not enough. `SESSION banner`, `SESSION superseded`, `OBS` and TLS handshake lines carry them too, and the journal holds such lines around a restart. Add `sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/IP/g'`;
  - publish a document through the loopback admin `/admin/docs/<name>` (draft → validate → publish; a non-hot document applies at the next restart).
- **404s are normal in bulk:** ~17–20 % of replies, the same client-only routes before and after a deploy (`notice.json`, `item/composite/multi/list`, `seasonpass/info/icon`, …). Compare with the minutes before instead of counting.
- **Never feed Python a heredoc in Git Bash** (it can hang waiting on stdin): write the script with the file tool and run it by path.
- **Restoring a file from git:** `git show <rev>:<path> > <path>` keeps LF; `git checkout` would write CRLF here (core.autocrlf).

### HANDOFF ACCEPTED — 2026-12-07 ~19:00 host time (Claude Code, main agent)

- **Loaded:** AGENTS, PLAN, CONTRACT, TESTING, DATASET and JICAMA in full; REFERENCE by section; HISTORY by its latest pair. The tree has only the 11 CRLF→LF files. Nothing deployed.
- **The Germany VPS is refunded (owner): no access any more.** Nothing depended on it.
- **Production at 18:30 (`8ae1cdd`, ~620 sessions):** healthz ok, `NRestarts 0`, 0 gameplay 429s, refused connections and dropped frames; slowest save 223 ms; CPU ~21 % used, ~15 % steal, ~64 % idle (steal 14–18 % since 14:40, no longer rising).
- **Player reports of 2026-12-07 evening. The owner said yes to all three fixes; the server fixes are on `main`, gate green, NOT deployed (needs the owner's go) and not device-tested:**
  1. **Endless spinner when buying in the Fashion Shop (aids 38033, 7697, 31117): the client's one-thread API queue is full of item-name lookups.** Evidence and numbers: REFERENCE "Known client-inherent limits", `items/*/some`. Seen on the reporters: 7697 had no logged API request from 11:55:53 to 12:01:11, then three shop tabs within 0.4 s; 38033's queue ran 35–53 s late three times and had not caught up 41 s after the 15:41 tick, when the session ended. Every Fashion Shop purchase that reached the server that day was answered within 120 ms: 142 with 200, 19 of 31117's with 400 "already owned" (61009). Only a client change removes the cause: **done in Raspberry `708346a`, reviewed and accepted 2026-12-07 ~22:30 (CONTRACT §10).** The Android APK is built (path in Raspberry's PLAN); the IPA still has to be built on the Mac; ARMv7 and iOS never ran on a device. Once the owner has released it and players have updated, measure again with `qdelay.py` and `ssrate.py` (`%TEMP%\opencode\cherry\apiqueue-20261207\`) and watch for 429s.
  2. **Room Edit save/load spinner:** the same queue [I], plus preset pictures that answer 400 because the request has no `ctime` (REFERENCE "Quick-pick presets"). 7697 hit it at 12:31:46 (nine pictures) and left without saving. **Built:** `ctime` is read from the oid. After a deploy, `lineplay/r/download.nhn` 400s should stop.
  3. **Gifts to non-friends are refused (aid 2023):** Cherry's own rule, stricter than the original (REFERENCE "Home menu", Gift Shop). **Built:** any player with an avatar can receive; a blocked sender's message is hidden the way the original did it. After a deploy, `gift reject … (not a friend)` should be gone.
- **Gift rows overlap in the What's NEW Bell list (owner report):** a stock layout bug (REFERENCE "Known client-inherent limits"). **Built, not deployed:** Cherry leaves mail alerts out of that list and its badges. To undo it, drop `POSTBOX_RECEIVE` from `web` `hiddenAlert`. Raspberry skipped the client fix, as agreed.
- **Staff panel (owner request), built, not deployed:** removing a picture, diary entry or comment returns to the filtered page it was on (`admin` `backTo`).
- **Recycle Bin, diary pages, report photos, country.is only, moderators publish documents, image filter (owner requests, 2026-12-07/08), built, gate green, NOT deployed (owner, 2026-12-08: "not yet"):** AGENTS code map "Recycle Bin" and "Image filter", "Country lookup", Staff roles. Pages checked in a browser with sample data; the OpenAI call was checked with the owner's key and generated pictures.
  - **The deploy has a migration (schema v15 and v16, additive):** build first (`cherry-build <commit>`), then stop Cherry, copy `cherry.db`, deploy (host notes). An older build refuses the new schema, so a rollback needs that copy.
  - **The image filter starts off.** At the deploy put the owner's key (PC: `%LOCALAPPDATA%\Cherry\deploy\openai-moderation.key`) into `<data.dir>/secrets/openai.key` (owner cherry, mode 600), then the owner picks the mode in Settings. The host must reach api.openai.com.
  - **Device check after the deploy:** a refused photo shows "Failed to register photo. Please register again." and the banner, in the diary editor, an edit and the profile photos. No test picture that is really flagged exists: set a category to 1 % for the test.
  - **Until the deploy, deletes and edits in production are final.**
  - **After the deploy:** the country lookup works through every avatar with a known network (about 7,300 had only the phone's country); most are placed within the first rounds. About 1,400 have not connected since 2026-11-30 and stay Unset until they do.
  - **Upload numbers behind the filter's rate:** 1,054 / 1,062 diary photos on 2026-12-05 / 12-06, at most 8 in any 60 s and 118 in an hour. The owner's OpenAI tier is Build (500 requests, 20,000 tokens a minute). OpenAI sends no rate limit headers and documents no tokens per picture (forum estimates 300–765), hence 25 a minute by default.
  - **Offered to the owner, not asked for:** a Restore button; guestbook entries in the bin.
- **Open item 2 above (the earlier shop/recycle report) probably has the same cause as 1 [I].**

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
