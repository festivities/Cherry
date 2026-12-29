# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-29 ~21:32 (Antigravity, main agent; HANDOFF ACCEPTED; `68ef59c` live in production — other-species items removed and refunded)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### HANDOFF INITIATED — 2026-12-29 ~16:20 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production, code map), the table "State of the requests" in CONTRACT.md §10 and anything newer in Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only). Then check `git log`, `git status`, `main` = `origin/main`, CI, and append **HANDOFF ACCEPTED**.
- No subagent, IDA lease or device task is active. The previous pair is in HISTORY: "handoff pair 2026-12-29 ~14:30 → ~16:20".

**What this session did: three things built and pushed, NOTHING DEPLOYED (no schema change, no phone test):**
1. **Shared links** (`d0d0c50`): Share Diary and Share Your Room answer with a link to the operator's web client, setting `links.web-url`. REFERENCE "Shared links".
2. **Diary profile pictures** (`d0d0c50`): they never worked in the app (upload path `/lineplay/p/` was 404; 0 of 13,670 accounts had one). REFERENCE "Diary profile pictures".
3. **Staff search** (the commit "fix(staff): …" after it; owner report 2026-12-29, "Something went wrong. The server log has the detail."): the header search and the Chat page read the 13-million-row chat log for a limited time instead of failing. AGENTS code map "Staff searches of the chat log". The script `chat.js` ("Search older messages") was not tried in a browser.

**Waiting for the owner:** the deploy of all three in one go. Order the owner chose:
- Strawberry (the web client, `D:\Dev\projects\Strawberry`, a separate repo, read-only from here; its agent has the owner's relay and is working) first ships `/?diary=<aid>` and `/?room=<aid>`. The owner checks such a link and then says "deploy". **Not said yet: do not deploy before.**
- At the deploy: CI green; back up `/home/cherry/cherry.json` and add `links.web-url` BEFORE `cherry-deploy`, so one restart does both. The address is in the private notes `%LOCALAPPDATA%\Cherry\deploy\vps.md`, "Waiting for the next deploy". The running `d31e6fe` refuses the unknown key: a rollback needs the old `cherry.json` too.
- After it, look at: `POST /lineplay/p/upload.nhn` 200 followed by `POST /v4/profile/image` 200 (before: 404 and 400); `cherry: profile photo save refused` lines; `avatar/generatelink` 200; a header search for a rare name on the staff panel; the pictures on a phone (big one and thumbnails square, not stretched).

**Decided by the owner (2026-12-29):** no Hearts for Diary profile pictures (the app hides the button); the Guestbook answer rule stays, because "Write Back" opens the writer's Guestbook and sends no answer (REFERENCE "Guestbook Write Back and Reply").

**State.**
- **Production:** code `d31e6fe`, schema v16, public sign-ups open. Never deploy, restart or touch the database without the owner's go. Rollback of what runs now: AGENTS "Going back".
- **Repo:** 9 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified without any content difference (line endings): stage named paths only.
- **Backups:** the next weekly B2 run is Monday 2027-01-04.
- **Asset export base:** AGENTS "Production", last line.

**Next:**
0. **No phone has confirmed the species separation.** Look at: the Closet of a player who owned the other species' items, an outfit save there, the Gift Shop as a human and as an animal, a gacha pull as an animal. **Offered, not decided:** animal clothes for the Boss Coin office, Ride Point shop, spins and Atelier (animals find no clothes of their own there; the Atelier lists its four human garments to them and refuses to make them).
1. **No phone has confirmed the new MENU.** Look at these first: the MENU labels and pictures; the SHOP cells and that each opens its shop; the Event row's banner and that it opens Treasure World; the hire button in the Butler Book (the card of a butler not hired is new on the wire; three hires within three minutes of the deploy are a good sign); the Fashionistas message. A player who cannot find a screen: REFERENCE "Home menu", last bullet, says where each one is now.
2. **Deferred by the owner, do not start unasked:** (a) **Fashionistas Unite!** itself: it can be built, and what the client, the backups and Cherry would each bring is in REFERENCE "Home menu"; (b) the 64 original landscapes that are not offered (REFERENCE "Garden landscapes"); (c) decor thumbnails: `composeRoomDP` (`thumbs/dpimage.go`) draws only the first layer, so many houses and workshops lack roofs and walls, on a canvas cut to the sprite instead of 130x100; 115 items have both an original `dp.png` and sprites to calibrate against; (d) pushes to a closed app (REFERENCE "Notifications", last part).
3. **Offered, not decided:** the strip of round event icons, which the original MENU most likely had (cropped out of the screenshots). The client draws it in the MENU and on the EVENT screen from `eventIconList`; the originals are in the asset folder.
4. **The changes of `5440664` and `56036b2` have no phone confirmation either:**
   - Settings > Notifications and Settings > Privacy: the switches show on, one switched off is still off after a restart of the app.
   - A stranger's visit to a closed Garden ends once in their own Garden with the banner "This Garden is for friends only." `garden-room-enter refused` for the same pair again and again within seconds would be a loop (not expected).
   - A Broadcast reaches a player with notifications off (`treasure_world`/`IPC`; proven in the client's code only).
   - A pet notice on the phone while the app is closed (too many: `petNotiYn` in `store/noticonfig.go`); banners for friends' posts (too many: `frndDiaryRcvYn`, `store/privacy.go`).
   - A player at the friend limit reads "Cannot send Friend Request as you have reached the max no. of friends." in the search or Suggested. The log shows only status 400, not the `errorCode`.
   - The owner's own choice, already told: the friends limit is still 500 and My Pins went from 500 to 50 (read 2026-12-28 01:33; probably a mix-up).
5. **The three changes of 2026-12-27 20:15:** pet hearts (`heart sent aid=… to=pet:…`, `pet heart refused`), Diary visitors (`diary visit save` lines would be failed saves), Player limits. No phone confirmation.
6. **Boss Fish on Android (`48ae3b7`):** the first Android catch closed normally (2026-12-27 18:41). A restart has `GARDEN leave` right before the boss leave; if one still gets stuck, start from `%TEMP%\opencode\cherry\boss-exit-20261227\`.
7. **`miaw-recordings-20240517`:** leave them alone; they are for something else later (owner, 2026-12-28).
8. **Fitted Guestbook pictures are a trial** (`a22fc98`): offered and not decided: a minimum avatar size. To go back entirely, drop `avFit` and raise `avatarVersion`.
9. **"Worn items", Style Magazine and the Guestbook crash fix (`77a8f8d`):** no word from a player yet (REFERENCE; the crash is judged from the logs as in REFERENCE "News").
10. **A drawing looks wrong:** get the avatar id and compare with the app's own picture. The renderer is `internal/thumbs/avatar.go`; raise `avatarVersion` with every change. Working files: `%TEMP%\opencode\cherry\avatar-render-20261227\`.
11. News: if a reporter still crashes there, ask for the phone model and the time. The New Year season (01-01) brings the next News banner; Winter runs to 01-05.
12. **`PUT setting/sound/<true|false>` has no route** (404): the game sound switch is probably not kept. Not reported by a player.

**Closed by the owner. Do not bring these up; the facts are only for a player report or a question:**
- **Kept Guestbook outfits:** older entries follow the current outfit; do not backfill them.
- **Slow shops after the Froggie items:** only if a player reports it. Ask for the phone, the avatar type and the seconds, and look at the `itemlist/FACC|MACC|AACC` durations (24,585 rows for humans, 26,862 for animals; 0.3–0.8 s on the server).
- **Selling incomplete items: refused.** "I refuse to serve anything incomplete." The importer's rules stay, the dye mask rule included (DATASET.md §3).
- **An automated third-party service** (hosted on Vercel, User-Agent `LINEPLAY/…`) creates and deletes avatars to send Hearts and polls News. Leave it out of statistics (`X-Vercel-Id`): most sign-ins and avatar hearts in the logs are its own.
- **The image filter's switch to "Block"** (2026-12-08). Photos waiting for their first check at the switch are judged under Block; photos that Watch mode flagged stay. A refused photo shows "Failed to register photo. Please register again." plus the banner. "Wait for an answer" should stay at 5 s; 429s in the lines `cherry: image filter …` mean that "Photos a minute" is too high.
- **Raspberry's build `708346a`** (no more endless spinner in the Fashion Shop and Room Edit). An older app keeps the problem: ask for the build first when a player reports it.

**Open items (ask the owner what comes first):**
1. **Connection limits:** one address may hold 2,048 connections; the busiest one had 86 at 03:00. Count them on a normal evening (`ss -Htn state established`, grouped by peer address, masked), then propose a lower value: carrier networks share addresses, and a client opens up to 33 connections.
2. **Not device-tested, live:** the changes of 20:15 and 23:05 on 2026-12-27, of 01:28 and 03:31 on 2026-12-28 and of 14:18 on 2026-12-29, "Worn items" and Style Magazine, gifts to non-friends, preset pictures, the hidden mail alerts, `7a37812` (lost login), `aa7d027` (Garden recycling), the image filter fixes and session port limits of `a675a87`.
3. **A player says uploads fail:** look at their picture storage first (100 MiB each). Deleting photos frees nothing; the owner can raise "Picture storage per player" or delete photos from the Recycle Bin for good.
4. **CPU steal on the host:** 14–18 % in the evening of 2026-12-07, 7.2 % on 2026-12-26 20:00–22:00 (72 % idle). No lag reports tied to it. Only the provider can change it: give the owner the `sar -u` numbers if evenings run short.
5. **Copies on the host to delete, ask the owner first:** `backup-pre-p2p6-20261206/`, `backup-pre-qbe1-20261206/` (both due since 2026-12-13), `backup-pre-froggie-20261227/` (140 MB, the rollback of the Froggie items; due about 2027-01-03), `backup-pre-e62a32a-20261208/` (3.2 GB), `backup-pre-68ef59c-20261229/` (5.2 GB, cold pre-refund DB backup; due after a few good days). ~144 GB are free, so nothing is urgent.
6. **Dyeable garments the server does not know:** `dyeFlagged` (`internal/economy/dye.go`) is a fixed list of 52 from 2026-11-23. Later donations brought more garments with part masks (e.g. `dress/235108554`), so their `dp_mask.png` answers 404 (the dye cell shows its warning icon, nothing breaks). 64 served garments had part masks before Froggie, 28 of them no original `dp_mask.png`; `thumbs.ServeDyeMask` composes one for a listed garment. Fix: scan the artsitem flags again and extend the list.
7. **Froggie leftovers:** 1,973 incomplete ids were left out; only a donation that completes them can bring them in. The banners (1,312 event popups in en/ko, 1,932 gacha pictures) are used nowhere.
8. **Device check of the 2026-12-06 features on AVD Raspberry.** It signs in aid 10 and ends the owner's iPhone session: ask first. The Circle respawn after a skin change, the tw table in game language 14, the Square theme 12/13 "Invite Friend" quirk, one `diary*` Avatar Pic frame, the 21 completed pets.
9. **A pet's owner gets a banner for a heart but no News row** (`PET_HEART_RECEIVE`; the builder exists, nothing raises it). Check the client's cell for empty picture paths before ever sending the row (REFERENCE "News").
10. **Carried:** offered and not asked for: a Restore button in the Recycle Bin, guestbook entries in it; the player reports of 2026-12-06 (owner undecided); the earlier backlog in HISTORY (2026-12-03 handoff).

**Practical notes:**
- **VPS work:** main-agent-only (AGENTS "Production deploy"). Job logs and scratch files go to `/home/cherry/logs/` and only the ones you made are deleted afterwards; the read-only tool refuses chained commands with `curl` or `systemctl` (use the run tool).
  - **Mask player addresses:** `grep -v " REQ "` is not enough. `SESSION`, `OBS`, `refused remote=` and TLS handshake lines carry them too. Add `sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/IP/g'`.
  - **A question for the logs or the database:** upload a small `python3 -I` script that prints counts only, run it with `sudo -u cherry nice -n 19`, delete it. A log hour is large: take sample hours with two workers (48 hours in 31 s) instead of all 14 days; a check across the full hour must read both the `.log.gz` and the new `.log`.
- **Session port lines:** `SESSION hello … i/o timeout` and `SESSION read … i/o timeout` are the limits of 2026-12-08 at work: a batch 10 minutes after every restart, then one per idle app every 10 minutes.
- **404s are normal in bulk** (REFERENCE "Home menu", "still 404, harmless"): compare with the minutes before instead of counting.
- **Measure before choosing a limit.** "Players never reach it" was wrong for the guestbook limit, and "a few seconds" for the session login would have cut off 18 % of real logins.
- **Never run a bare `python -` or feed Python a heredoc in Git Bash** (it hangs; again on 2026-12-27 and 2026-12-29): write the script with the file tool, run it by path with `</dev/null`.
- **The whole gate in 85 seconds:** `bash %TEMP%\opencode\cherry\gate.sh <scratch folder>` runs every part side by side and prints one line per part (47 parts, all `rc=0`).
- **CI takes 4–8 minutes.** The owner wants it green before a deploy. Stuck or GitHub down: githubstatus.com tells; a new push starts a fresh run.
- **Staff page checks without a server:** a temporary test that writes `c.get(path).body` to a folder, `staff.css` beside it, then headless Edge `--screenshot`.
- **Restoring a file from git:** `git show <rev>:<path> > <path>` keeps LF; `git checkout` would write CRLF here (core.autocrlf).
- **A refusal by the auto-mode classifier** (commits and pushes, several times): never work around it. Keep commit and push in separate calls; give the owner the command to run with `!`, or ask.
- **Date-driven features** (`calendars.json` seasons) can break without a deploy: when something fails "by itself", compare the start time with the season windows first.
- **An asset update that only adds a few files:** `menu-original-20261228\menu-host.py` (stage, apply, rollback; change its paths and `KEY`).
- **An asset update of any size:** `froggie-diff-20261227\scripts\froggie-host.py` has stage, apply, verify and rollback (580,000 files in about 4 minutes; change its constants); `hosttest.py` beside it rehearses all four on a small fake host.
- **Before a test hangs for minutes:** run it with `-timeout 25s` and read the stack. A test that puts rows into memory while `testutil.UseDatabase` is attached panics under `SocialMu`, and its cleanup then waits forever.
- **A push may need the owner's word:** the auto-mode classifier refused `git push` three times on 2026-12-27 and let the exact command through after the owner allowed it.
- **A question about the client:** copy the pristine `libgame.so.i64` to `lib\arm64-v8a\libgame-<job>.i64` (under a second), decompile by name with `idautils.Names()`, close, delete the copy.

### HANDOFF ACCEPTED — 2026-12-29 ~16:25 host time (Antigravity, main agent)

Context loaded from `.agents/` (AGENTS, PLAN, REFERENCE, CONTRACT, DATASET, TESTING, and Raspberry's CONTRACT §4) and host notes `/home/cherry/AGENTS.md`. State matched the snapshot: `HEAD` = `origin/main` = `1b0442d` (code `35f4833`), CI run `52479706592` passed green, and the 9 CRLF-flagged files under `internal/` had no content changes.

**Deployed on the owner's go ("Strawberry is ready, deploy"):**
- Backed up `/home/cherry/cherry.json` to `/home/cherry/cherry.json.bak-20261229-links`, added `links.web-url` (pointing to the web client address in the private `vps.md`), and deployed **`35f4833`** (including `d0d0c50` shared links + Diary Profile tab pictures, and `35f4833` time-bounded staff chat-log searches) via `systemd-run` (`cherry-deploy-35f4833.service`).
- **Rollout & checks:** banner to 478 sessions at `16:21:52` (0 failed), clean shutdown `16:22:01`, listening `16:22:25` (33 s from banner). Until `16:24:25`: `healthz` ok, `cherry` and `cherry-backup.timer` active, `NRestarts=0`, 0 5xx / 429 / panics / frame limits / refused connections, `checkSession` 327×200 and 1×404, `POST /v4/profile/image` 2×200 with 0 `profile photo save refused`. No `/lineplay/p/upload.nhn` or `avatar/generatelink` requests arrived in the first two minutes; not device-tested yet.
- **Rollback note:** `d31e6fe` refuses the unknown key `links.web-url`, so a rollback must restore `/home/cherry/cherry.json.bak-20261229-links` before `cherry-deploy --rollback`.
- **Still to watch / confirm on a phone and staff panel:** `POST /lineplay/p/upload.nhn` 200 → `POST /v4/profile/image` 200, square big/thumbnail Diary profile pictures, `avatar/generatelink` 200, and a staff header search / Chat page "Search older messages" (`chat.js`) in a browser.

**Follow-up accepted & deployed — 2026-12-29 ~21:28 host time (Antigravity, main agent, on the owner's go):**
- Owner chose to remove and refund all other-species clothing items directly to Gems balances under standard recycle rules (0 Gems for `GiftPaid` gifts, unclaimed cross-species gift mails no longer adding to inventories) instead of hiding them.
- Built, tested (full local gate + CI run `52529395752` green), backed up `cherry.db` cold (`backup-pre-68ef59c-20261229/`, 5.2 GB), and deployed **`68ef59c`**: `economy.MigrateSpeciesItems()` updated **8,997** accounts (**8,503** refunded **278,177,030 Gems**, **1,605,185** items removed including **24,208** gifts at 0 Gems; `ItemCodes`/`PaidPrices`/`DyeColors`/`StyleSlots`/`Wishes` cleaned). Banner to 634 sessions at `21:27:20` (0 failed), listening `21:28:42`, `healthz` ok `21:28:43`, `NRestarts=0`, 0 5xx/429/panics/frame limits/conn refusals; read-only DB check confirmed **0** remaining other-species codes across all fields and **8,503** `species:refund:%` ledger rows summing to **278,177,030 Gems**. Not device-tested yet.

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
