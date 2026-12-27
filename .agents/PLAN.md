# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-28 ~01:35 (Claude Code, main agent; HANDOFF INITIATED; `56036b2` is live: friend limit messages, on top of `5440664`)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### HANDOFF INITIATED — 2026-12-28 ~01:35 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production, code map), the table "State of the requests" in CONTRACT.md §10 and anything newer in Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only). Asset work: DATASET.md too. Then verify `git log -1` (this docs commit), `git status` and that `main` = `origin/main`, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active.
- The previous pair is in HISTORY: "handoff pair 2026-12-27 ~23:20 → 2026-12-28 ~01:35".

**HANDOFF ACCEPTED — 2026-12-28 (Claude Code, main agent).** `main` = `origin/main` = `1d38bf8`; no corrections. New task from the owner: the MENU and its Shop screen as in the original (`milkwhiskers-references-20261228` in the archive, three screenshots).

**What this session did (all live on the owner's go: the first three since 2026-12-27 23:05 as `5440664`, the last since 2026-12-28 01:28 as `56036b2`):**
- **Four Gardens use their original thumbnails** (`c3b1070`): Spring forest, Poolside deck, Frosty lavender, Gothic night. Their drawn items had been bought 3,847 times; `store.retiredLandscapes` turns the old codes into the originals at every load. REFERENCE "Garden landscapes". The packs do hold the sky (tile numbers), against what the docs said.
- **Notifications** (`36f4a5e`): a banner for every News alert, for gifts, staff mail and pet hearts; the notification settings are sent in full, kept and obeyed (3 of 24 switches before, and a missing one counts as off); Broadcast, the restart banner and staff notices reach players who switched notifications off. REFERENCE "Notifications: what exists, settings, limits".
- **Privacy settings, friends' Diary posts, Circle codes** (`5440664`): REFERENCE "Settings > Privacy". Circle codes read `ZA-1234-5678`, worked out from the circle's id (`economy.CircleCodeOf`), nothing migrated; the old numbers still work in the search.
- **Friend limit messages** (`56036b2`): a full friend list is named (`errorCode` 19503/19504) instead of "Network Error", and answering a waiting request with an own request checks the friend limit too. REFERENCE "Friend request refusals".
- **Checked on production, `56036b2` until 01:31:** 389 sessions got the banner, 29 s from banner to listening, healthz ok, NRestarts 0, 0 5xx/429/panics/refused connections, five friend requests and accepts answered 200. No player had met a full list yet.
- **Checked on production, `5440664` until 23:09:** 473 sessions got the banner, 29 s from banner to listening, NRestarts 0, 0 5xx/429/panics/refused connections, 1,207 Garden entries and none refused; the new banners reached real players (Diary likes, comments and posts, Guestbook, gifts); the four thumbnails match the originals by MD5.

**State.**
- **Production:** code `56036b2`, schema v16, public sign-ups open. Never deploy, restart or touch the database without the owner's go.
- **Rollback:** `cherry-deploy --rollback` returns to `5440664`, needs nothing else and loses nothing. Going back further, to `6fc452e` or older, drops the saved notification and privacy settings of every account the older build saves, and it does not know the four original landscapes, so their buyers would not see them. Builds older than `e62a32a` need the database copy (AGENTS "Going back").
- **Repo:** CI green for `56036b2`; after it only docs. Nothing is waiting for a deploy. 10 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified without any content difference (line endings): stage named paths only.
- **Backups:** the next weekly B2 run is Monday 2026-12-28 06:00 (not yet run at this handoff).
- **Asset export base:** AGENTS "Production", last line.

**Next:**
0. **The original MENU, SHOP and EVENT screens (2026-12-28) are built and wait for the owner's go**, which has two parts: first the pictures into production's folder (`cherry-assets export`, DATASET §4: `static/cache/{hmmn_icn_img,mdsp_icn_img,event_icon}/` and one banner), then the deploy; the other way round needs one more restart. No schema change; `cherry-deploy --rollback` loses nothing. To look at on a phone: the MENU labels, the SHOP cells, the Event row's banner, the hire button in the Butler Book, the Fashionistas message. REFERENCE "Home menu". **Fashionistas Unite!** is deferred, do not start unasked.
1. **No phone has confirmed the changes of `5440664` and `56036b2`.** Look at these first, in this order:
   - Settings > Notifications and Settings > Privacy: the switches show on, one switched off is still off after a restart of the app.
   - A stranger's visit to a closed Garden ends once in their own Garden with the banner "This Garden is for friends only." `garden-room-enter refused` for the same pair again and again within seconds would be a loop (not expected: scene 2702 goes home).
   - A Broadcast reaches a player with notifications off (`treasure_world`/`IPC`; proven in the client's code only).
   - A pet notice on the phone while the app is closed. If players find them too many: `petNotiYn` in `store/noticonfig.go`.
   - Too many banners for friends' posts? The default is on (`frndDiaryRcvYn`, `store/privacy.go`).
2. **The owner deferred, do not start unasked:** (a) the 64 original landscapes that are not offered (match each to its pack by the sprites, then fish spots, NPC tiles, names; REFERENCE "Garden landscapes"); (b) decor thumbnails: `composeRoomDP` (`thumbs/dpimage.go`) draws only the first layer, so many houses and workshops lack roofs and walls, and on a canvas cut to the sprite instead of 130x100; 115 items have both an original `dp.png` and sprites to calibrate against; (c) pushes to a closed app: feasible on Android with a Firebase project of the owner's and a Raspberry change, not on sideloaded iPhones (REFERENCE "Notifications", last part).
3. **Friend limit messages (live since 2026-12-28 01:28).** To check: a player at the friend limit reads "Cannot send Friend Request as you have reached the max no. of friends." in the search or Suggested (the profile card always says "Failed to request friend."). The request log shows only `/v4/friend/apply/` with status 400, not the `errorCode`; a search for `19503` finds request numbers.
   - **The owner's choice on Owner Settings, already told, no deploy needed:** the owner raised the unanswered friend requests to 2,500, but **the friends limit is still 500** and My Pins went from 500 to 50 (read again 2026-12-28 01:33; probably a mix-up). 15 players hold 50 or more pins; they keep them but cannot add one.
4. **The three changes of 2026-12-27 20:15 have no phone confirmation either.** Pet hearts: `heart sent aid=… to=pet:…` and `pet heart refused` lines; a refusal shows "Please try again later." Diary: `diary visit save` lines would be failed saves.
5. **Boss Fish on Android (`48ae3b7`, live since 17:19): the first Android catch closed normally** (18:41: the leave 22 s after the catch, then `SQUARE enter … theme=6` at once; before the fix 46 of 49 Android catches ended in an app restart). Look at a few more: a restart has `GARDEN leave` right before the boss leave. If one still gets stuck, start from `%TEMP%\opencode\cherry\boss-exit-20261227\`.
6. **`miaw-recordings-20240517`**: leave them alone; they are for something else later (owner, 2026-12-28). Do not survey them or offer to.
7. **Fitted Guestbook pictures are a trial** (`a22fc98`). With a full scene the avatar is less than half its old size. If players or the owner dislike that, offered and not decided: a minimum avatar size. To go back entirely, drop `avFit` and raise `avatarVersion`.
8. **"Worn items" and Style Magazine:** no word from a player yet. The client's own limits are in REFERENCE (same avatar type only, not on official accounts; a face says "not for sale").
9. **The Guestbook crash fix (`77a8f8d`) has no phone confirmation.** To judge it from the logs: the guestbook as the last request before the app starts again within 60 s, on Android, against the numbers in REFERENCE "News".
10. **A drawing looks wrong:** get the avatar id and compare with the app's own picture. The renderer is `internal/thumbs/avatar.go`; raise `avatarVersion` with every change. Working files: `%TEMP%\opencode\cherry\avatar-render-20261227\`.
11. News: if a reporter still crashes there, ask for the phone model and the time. The New Year season (01-01) brings the next News banner; Winter runs to 01-05.
12. **`PUT setting/sound/<true|false>` has no route** (404): the game sound switch is probably not kept. Seen while building the other two, not looked into, not reported by a player.

**Closed by the owner. Do not bring these up; the facts are only for a player report or a question:**
- **Separating human and animal clothes:** tried and taken back (2026-12-27). Both may wear both; only hair and faces are bound to a species.
- **Kept Guestbook outfits:** older entries follow the current outfit; do not backfill them.
- **Slow shops after the Froggie items:** only if a player reports it. Ask for the phone, the avatar type and the seconds, and look at the `itemlist/FACC|MACC|AACC` durations (24,585 rows for humans, 26,862 for animals; 0.3–0.8 s on the server).
- **Selling incomplete items: refused.** "I refuse to serve anything incomplete." The importer's rules stay, the dye mask rule included (DATASET.md §3).
- **An automated third-party service** (hosted on Vercel, User-Agent `LINEPLAY/…`) creates and deletes avatars to send Hearts and polls News. Leave it out of statistics (`X-Vercel-Id`): most sign-ins and avatar hearts in the logs are its own.
- **The image filter's switch to "Block"** (2026-12-08). Photos waiting for their first check at the switch are judged under Block; photos that Watch mode flagged stay. A refused photo shows "Failed to register photo. Please register again." plus the banner. "Wait for an answer" should stay at 5 s; 429s in the lines `cherry: image filter …` mean that "Photos a minute" is too high.
- **Raspberry's build `708346a`** (no more endless spinner in the Fashion Shop and Room Edit). An older app keeps the problem: ask for the build first when a player reports it.

**Open items (ask the owner what comes first):**
1. **Connection limits:** one address may hold 2,048 connections; the busiest one had 86 at 03:00. Count them on a normal evening (`ss -Htn state established`, grouped by peer address, masked), then propose a lower value: carrier networks share addresses, and a client opens up to 33 connections.
2. **Not device-tested, live:** the changes of 20:15 and 23:05 on 2026-12-27 and of 01:28 on 2026-12-28, "Worn items" and Style Magazine, gifts to non-friends, preset pictures, the hidden mail alerts, `7a37812` (lost login), `aa7d027` (Garden recycling), the image filter fixes and session port limits of `a675a87`.
3. **A player says uploads fail:** look at their picture storage first (100 MiB each). Deleting photos frees nothing; the owner can raise "Picture storage per player" or delete photos from the Recycle Bin for good.
4. **CPU steal on the host:** 14–18 % in the evening of 2026-12-07, 7.2 % on 2026-12-26 20:00–22:00 (72 % idle). No lag reports tied to it. Only the provider can change it: give the owner the `sar -u` numbers if evenings run short.
5. **Copies on the host to delete, ask the owner first:** `backup-pre-p2p6-20261206/`, `backup-pre-qbe1-20261206/` (both due since 2026-12-13), `backup-pre-froggie-20261227/` (140 MB, the rollback of the Froggie items; due about 2027-01-03), `backup-pre-e62a32a-20261208/` (3.2 GB). 151 GB are free, so nothing is urgent.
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
- **Never run a bare `python -` or feed Python a heredoc in Git Bash** (it hangs; once more on 2026-12-27): write the script with the file tool, run it by path with `</dev/null`.
- **The whole gate in 85 seconds:** `bash %TEMP%\opencode\cherry\gate.sh <scratch folder>` runs every part side by side and prints one line per part (47 parts, all `rc=0`).
- **CI takes 4–8 minutes.** The owner wants it green before a deploy. Stuck or GitHub down: githubstatus.com tells; a new push starts a fresh run.
- **Staff page checks without a server:** a temporary test that writes `c.get(path).body` to a folder, `staff.css` beside it, then headless Edge `--screenshot`.
- **Restoring a file from git:** `git show <rev>:<path> > <path>` keeps LF; `git checkout` would write CRLF here (core.autocrlf).
- **A refusal by the auto-mode classifier** (commits and pushes, several times): never work around it. Keep commit and push in separate calls; give the owner the command to run with `!`, or ask.
- **Date-driven features** (`calendars.json` seasons) can break without a deploy: when something fails "by itself", compare the start time with the season windows first.
- **An asset update of any size:** `froggie-diff-20261227\scripts\froggie-host.py` has stage, apply, verify and rollback (580,000 files in about 4 minutes; change its constants); `hosttest.py` beside it rehearses all four on a small fake host.
- **Before a test hangs for minutes:** run it with `-timeout 25s` and read the stack. A test that puts rows into memory while `testutil.UseDatabase` is attached panics under `SocialMu`, and its cleanup then waits forever.
- **A push may need the owner's word:** the auto-mode classifier refused `git push` three times on 2026-12-27 and let the exact command through after the owner allowed it.
- **A question about the client:** copy the pristine `libgame.so.i64` to `lib\arm64-v8a\libgame-<job>.i64` (under a second), decompile by name with `idautils.Names()`, close, delete the copy.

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
