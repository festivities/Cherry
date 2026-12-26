# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-27 ~03:30 (Claude Code, main agent; HANDOFF INITIATED; Guestbook crash fixed and whole-body pictures drawn by Cherry, live as `77a8f8d`)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-12-27 ~01:50 → 2026-12-27 ~03:30 (section "From PLAN.md — handoff pair 2026-12-27 ~01:50 → 2026-12-27 ~03:30": the Guestbook crash, Cherry-drawn whole-body pictures), the one before 2026-12-10 ~03:40 → 2026-12-27 (section "From PLAN.md — handoff pair 2026-12-10 ~03:40 → 2026-12-27": `806bc68` live, the News crash found and fixed), the one before 2026-12-08 ~04:40 → 2026-12-10 (section "From PLAN.md — handoff pair 2026-12-08 ~04:40 → 2026-12-10": `a675a87` live, the staff Diary feed's guestbook and the digits-only Player filter), the one before 2026-12-08 ~01:10 → 2026-12-08 ~02:40 (section "From PLAN.md — handoff pair 2026-12-08 ~01:10 → 2026-12-08 ~02:40": review since `0e0d8ab`, image filter and session port fixes, the connection flood), the one before 2026-12-07 ~15:00 → 2026-12-07 ~19:00 (section "From PLAN.md — handoff pair 2026-12-07 ~15:00 → 2026-12-07 ~19:00": shop, room edit and gift reports, Raspberry's lookup fix, Recycle Bin, image filter), the one before 2026-12-07 ~07:15 → 2026-12-07 ~12:50 (section "From PLAN.md — handoff pair 2026-12-07 ~07:15 → 2026-12-07 ~12:50": production in East Asia, the Germany VPS wiped, the shop/recycle report and its two fixes), the one before 2026-12-06 ~21:50 → 2026-12-07 ~00:40 (section "From PLAN.md — handoff pair 2026-12-06 ~21:50 → 2026-12-07 ~00:40": P2–P6 live, a first-launch report, the VPS move under consideration), the one before 2026-12-06 ~17:16 → 2026-12-06 ~18:00 (section "From PLAN.md — handoff pair 2026-12-06 ~17:16 → 2026-12-06 ~18:00": P2–P6 review with the spin fix, player reports, optimizations built and undone, P2–P6 deployed as `7739142`), the one before 2026-12-06 ~14:40 → 2026-12-06 ~17:08 (section "From PLAN.md — handoff pair 2026-12-06 ~14:40 → 2026-12-06 ~17:08": Raspberry `/notice/` closed, P6, P2, P3+P4, P5 all implemented and CI green), the one before 2026-12-05 ~05:30 → 2026-12-06 (section "From PLAN.md — handoff pair 2026-12-05 ~05:30 → 2026-12-06": qbe integrated, `cherry-assets export`, qbe assets live in production), the one before 2026-12-05 ~04:20 → 2026-12-05 ~05:18 (VPS 100→140 GB resize reboot, CDN `server.hostnames` + Cloudflare Full (strict)).

### HANDOFF INITIATED — 2026-12-27 ~03:30 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production, code map), CONTRACT.md §10 (newest entries) and Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only). Then verify `git log -1` (this docs commit), `git status` and that `main` = `origin/main`, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active.
- The previous pair is in HISTORY: "handoff pair 2026-12-27 ~01:50 → 2026-12-27 ~03:30".

**What this session did. Everything is live: `77a8f8d`, deployed 2026-12-27 03:22 on the owner's go.**
- **Player report: the Guestbook tab closes the app** (the reporter confirmed News and the Bell list work again). The News trap once more: an empty picture path makes the client open its `cache/` folder as an image. Cause, addresses and log evidence: REFERENCE "News", "The Guestbook has the same trap". Fixed in `a14d862`.
- **Whole-body pictures uploaded in the same second as the head were dropped** (`95bb67a`): kept now under their own name (REFERENCE "Profile pictures").
- **Player request: the picture should follow the outfit, at least in the Guestbook.** Built in `77a8f8d`: Cherry draws the whole body in the current outfit. **Owner's decision: for everyone, in the Guestbook only; the head picture the player chose stays everywhere else.** REFERENCE "Guestbook whole-body pictures".
- **Animated parts in shop previews** were misplaced (a pivot read as an offset); fixed in `77a8f8d`, previews are drawn again.

**State.**
- **Production:** `77a8f8d`, schema v16, public sign-ups open. Never deploy, restart or touch the database without the owner's go.
- **Rollback:** `cherry-deploy --rollback` returns to `577cf51` and needs nothing else, but brings the Guestbook crash back. Only `8ae1cdd` and older need the database copy `backup-pre-e62a32a-20261208/`.
- **The deploy:** banner to 196 sessions (0 failed) at 03:22:58, listening again 03:23:26 (28 s). Checked with GETs on the game port: 126 guestbook rows, all with a drawn picture; 74 pictures, all 200; first drawing 40 ms (median), 204 ms (max). Until 03:25: healthz ok, `NRestarts 0`, 0 5xx, 429, panics or frame limits, and real clients fetched drawings of their own.
- **Repo:** CI green for `77a8f8d`; after it only docs. 10 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified without any content difference: stage named paths only.
- **Backups:** the weekly B2 runs of 2026-12-14 and 2026-12-21 finished; the next is Monday 2026-12-28.
- **Cleaned up:** the unused `v3_*` item previews in the server's `dp-cache/` (562 MB) were deleted on the owner's word. A rollback to `577cf51` would draw them again on demand.
- **Local dataset:** the next `cherry-assets export -base` is still `%TEMP%\opencode\cherry\p2p6-export-20261206\p2p6.tar.plan.tsv` (= production).

**Next:**
1. **No phone has confirmed the Guestbook yet.** The owner was asked to open one, and the crash reporter to try the same guestbook again. To judge the crash from the logs: the guestbook as the last request before the app starts again within 60 s, on Android, against the numbers in REFERENCE; judge each open by the page as it was then.
2. **A drawing looks wrong:** get the avatar id and compare with the app's own picture. The renderer is `internal/thumbs/avatar.go`; raise `avatarVersion` with every change. Working files, a comparison sheet and the comparison test: `%TEMP%\opencode\cherry\avatar-render-20261227\`.
3. The other News reporters have been asked to try again. If one still crashes there, ask for the phone model and the time. Today's Best has no device confirmation. The New Year season (01-01) brings the next News banner; Winter runs to 01-05.

**Closed by the owner, 2026-12-27. Do not bring it up:** an automated third-party service (hosted on Vercel, User-Agent `LINEPLAY/…`) creates and deletes avatars to send Hearts and polls News for a few regular avatars. "Doesn't matter, it doesn't really hurt anyone." Leave it out of statistics (`X-Vercel-Id`).

**Closed by the owner, 2026-12-08: they have both handled. Do not bring them up, do not plan work on them.** The facts are only for a player report or a question:
- **The image filter's switch to "Block".**
  - Photos still waiting for their first check at the switch are judged under Block; photos that Watch mode flagged stay.
  - A refused photo shows "Failed to register photo. Please register again." plus the banner (read from the client's code, not seen on a device).
  - The client gives up after 15 s (5 s in builds before Raspberry `6226038`), so "Wait for an answer" should stay at 5 s. 429s in the lines `cherry: image filter …` mean that "Photos a minute" is too high.
- **Raspberry's build `708346a`** (no more endless spinner in the Fashion Shop and Room Edit). An older app keeps the problem, so ask for the build first when a player reports it. To compare the queue delay, if the owner asks: `qdelay.py` and `ssrate.py` in `%TEMP%\opencode\cherry\apiqueue-20261207\` (before: 19.6 % of ticks over 5 s late, 4.5 % over 30 s).

**Open items (ask the owner what comes first):**
1. **Connection limits:** one address may hold 2,048 connections; the busiest one had 86 at 03:00. Count them on a normal evening (`ss -Htn state established`, grouped by peer address, masked), then propose a lower "connections per address" to the owner: carrier networks share addresses, and new clients open up to 33 connections each.
2. **Session port limits:** `SESSION hello … i/o timeout` and `SESSION read … i/o timeout` lines are connections they ended. **Normal: a batch 10 minutes after every restart, then one per idle app every 10 minutes.** An app that is left open reconnects after a restart without logging in. The first 7 (04:22) were such connections; none was a logged-in session, and all 7 reconnected within 2 s. Without the limits, 119 silent connections were still open at 02:00, 70 minutes after the restart of 00:50.
3. **Not device-tested, live:** gifts to non-friends, preset pictures, the hidden mail alerts, `7a37812` (lost login), `aa7d027` (Garden recycling) and the three changes of `a675a87` (the image filter fixes, the session port limits). `806bc68` changes staff pages only. A player report about one of them is the first device evidence.
4. **A player says uploads fail:** look at their picture storage first. Deleting photos frees nothing; the owner can raise "Picture storage per player" or delete photos from the Recycle Bin for good. How close the largest accounts are was not measured.
5. **CPU steal on the host:** 14–18 % in the evening of 2026-12-07, but 7.2 % on average on 2026-12-26 20:00–22:00 (72 % idle). No lag reports tied to it. Only the provider can change it: give the owner the `sar -u` numbers if evenings run short.
6. **Copies on the host to delete, ask the owner first:** `backup-pre-p2p6-20261206/`, `backup-pre-qbe1-20261206/` (both due since 2026-12-13) and `backup-pre-e62a32a-20261208/` (3.2 GB; it was kept for the "lost account" reports of 2026-12-09). 155 GB are free, so nothing is urgent.
7. **Device check of the P2–P6 features on AVD Raspberry.** It signs in aid 10 and ends the owner's iPhone session: ask first. The Circle respawn after a skin change, the tw table in game language 14, the Square theme 12/13 "Invite Friend" quirk, one `diary*` Avatar Pic frame, the 21 completed pets.
8. **Carried:** offered and not asked for: a Restore button in the Recycle Bin, guestbook entries in it; the player reports of 2026-12-06 (owner undecided; large recycles may be faster with Raspberry's new build); max players 1,500; the earlier backlog in HISTORY (2026-12-03 handoff).

**Practical notes:**
- **VPS work:** main-agent-only, through the host's own MCP tools (names in the private notes). Read `/home/cherry/AGENTS.md` there first and add a log line after every change:
  - other light services may share the host: keep Cherry's files in Cherry's own places, nothing in `/root`; job logs and scratch go to `/home/cherry/logs/` and are deleted afterwards;
  - single-line commands only; upload a script for anything longer; long jobs via `systemd-run` (a call is cut off after two minutes);
  - **mask player addresses:** `grep -v " REQ "` is not enough. `SESSION`, `OBS`, `refused remote=` and TLS handshake lines carry them too. Add `sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/IP/g'`;
  - a deploy with a schema change: `cherry-build <commit>` first, then stop, copy `cherry.db`, `cherry-deploy <commit>` in one script, so that only the copy adds to the downtime. Without one, `cherry-deploy` alone: it builds before it stops.
- **Measure before choosing a limit:** "a few seconds" for the session login would have cut off 18 % of real logins. The logs have the times (connect, hello, first `lo`, bind).
- **404s are normal in bulk** (client-only routes such as `notice.json2`, `item/composite/multi/list`, `seasonpass/info/icon`): compare with the minutes before instead of counting.
- **Never run a bare `python -` or feed Python a heredoc in Git Bash** (it hangs; it did twice in the 2026-12-08 session): write the script with the file tool and run it by path.
- **CI stuck or GitHub down:** githubstatus.com tells; a new push starts a fresh run. The owner wants CI green before a deploy.
- **Staff page checks without a server:** a temporary test that writes `c.get(path).body` and `staticFiles` to a folder, then headless Edge `--screenshot`; for a script, a small fake server and `--dump-dom`.
- **Restoring a file from git:** `git show <rev>:<path> > <path>` keeps LF; `git checkout` would write CRLF here (core.autocrlf).
- **A refusal by the auto-mode classifier** (it refused a commit + push once on 2026-12-10; the owner then allowed it): never work around it. Give the owner the command to run with `!`, or ask.
- **The host's read-only tool refuses chained commands with `curl` or `systemctl`:** use the run tool for such read-only checks (`cherry.commit`, `/healthz`, `is-active`).
- **The whole gate in two minutes:** `bash %TEMP%\opencode\cherry\gate.sh <scratch folder>` runs every part of the gate side by side (big packages in chunks of `-test.list` with prebuilt race binaries) and prints one line per part. Keep checks and measurements to about a minute the same way: split what is independent, never skip it.
- **A docs or code commit refused by the auto-mode classifier** happened twice on 2026-12-27 (commit plus push in one command); the owner allowed the exact command and it went through on the retry.
- **A log question over many hours:** each hour's file is large. Run a script with `systemd-run` and `nice -n 19`, and pick sample hours instead of scanning all 14 days (one full scan was stopped after 10 minutes).
- **Date-driven features** (`calendars.json` seasons) can break without a deploy: when something fails "by itself", compare the start time with the season windows first.

### HANDOFF ACCEPTED — 2026-12-27 (Claude Code, main agent; the owner asked for all work as the main agent this session)

- `main` = `origin/main` = `5d2d983` at the start; the 10 files without a content difference are still in the tree.
- **New donation from Froggie.** Diffed by MD5 against production and every archive, then prepared for upload on the owner's word. Report, lists, scripts and the export: `%TEMP%\opencode\cherry\froggie-diff-20261227\`.
  - **The export adds** 581,097 files / 2.68 GB: 55,326 new ids of clothes, hair and faces, files for 23,427 served ids (21,809 original `dp.png`); 606 converted ids become originals. Clothes and faces on sale: 42,344 → 99,109. No served original changes.
  - **Left out:** 1,973 incomplete ids, 9,073 empty folders, 4 ids of another revision (`scrape.go`).
  - **Owner's decision:** NPC-only parts (previews marked "NPC") are sold like the rest: players may cosplay as NPCs.
  - **Risk:** the fashion ACC tab grows from 15,423 to 24,585 rows (human) and from 4,780 to 26,862 (animal; 7.97 MB raw, 217 KB gzip). The server needs 0.13 s for it; no phone was tested.
  - The banners (1,312 event popups, 1,932 gacha pictures) are used nowhere yet.
  - **Live since 2026-12-27 05:08** (AGENTS "Production"). **Next:** the owner tries the fashion ACC tab on an iPhone, best with an animal avatar. If it is too slow, shorten the list on the server or roll the assets back. The next export's base is `froggie-1.tar.plan.tsv` in the folder above, not the `p2p6` one named in the handoff block.
- `cherry-assets` reads the item folders in parallel now (`plan`: over 10 minutes → under 2).

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
