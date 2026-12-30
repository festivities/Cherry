# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-30 ~20:00 (Claude Code, main agent; HANDOFF INITIATED; `8124751` live in production — no player request walks the whole server any more, the host's CPU limit)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### HANDOFF INITIATED — 2026-12-30 ~18:00 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production, code map), the table "State of the requests" in CONTRACT.md §10 and anything newer in Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only; nothing new since 2026-12-07). Asset work: DATASET.md too. Then verify `git log -1` (this docs commit), `git status`, `main` = `origin/main`, CI green, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active.
- The previous pair is in HISTORY: "handoff pair 2026-12-30 ~04:20 → 2026-12-30 ~18:00".

**What this session did (live as `8124751` since 2026-12-30 19:42, earlier parts as `184d253` since 17:54 and `1b313ec` since 17:25; all on the owner's go):**
- **Players reported lag.** Two causes of the constant slowness, and a freeze behind it:
  1. **The host's provider limits the CPU** automatically after sustained high use (its support confirmed it). It shows as `%steal` in `sar -u`: 4 % at 01:10, rising from about 10:00, 50 to 54 % from 15:00 to 17:20. It goes away only when the use stays low for a while.
  2. **Cherry used far more CPU than it needed:** every shop list and purchase ranked the whole catalog, over 100,000 rows since the Froggie items of 2026-12-27 (about 45 % of the CPU, measured with `perf`). From 12-26 to 12-29 the CPU use grew 2.6 times for 35 % more requests.
  3. **Delete Avatar froze everybody** (21 s at 17:38, 2 s at 17:44): keeping the record of an avatar at least 3 days old read every whisper of the chat log (620,000 rows; `chat_log` has no index by receiver) under `store.AccountsMu`. 15 to 38 such deletes a day. Since `184d253` the chat is read before the lock, since `8124751` by index and kept in parts (`store.KeepAvatarChat`).
- **Fix of 2:** the day's deals, the clothing tabs and the gacha pools are built once per game day (`internal/economy/shopmemo.go`; AGENTS code map, "Kept shop values"). No schema, config or asset change.
- **Result of `1b313ec`:** typical durations before (17:18) and after (17:28 to 17:30): balance 809 / 5 ms, profile 3,674 / 39 ms, clothing list 3,722 / 14 ms, clothes buy 1,821 / 11 ms, gacha 2,101 / 19 ms. After `184d253` (17:55 to 17:56, 684 sessions): balance 17 ms, profile 123 ms, clothing list 24 ms, no 5xx, one slow spell of five seconds at 17:56 (bursts of Delete Avatar, fixed in `8124751`), `%idle` about 30, `%steal` about 36. **Not proven live yet:** no avatar with a kept record had been deleted by then; look at the slow `POST /v4/r/avatar/…` lines and check that nobody else waits.
- **Then the rest that grew with the server (`8124751`, the owner asked for all of it):** profiles, friend checks, News, badges, guestbooks, likes, writes, suggestions, random hosts and the Gift Shop walked every player's rows for one player's request. They use indexes now (AGENTS code map, "Rows of one avatar or post"). Measured with a growth test (27 requests on a small server and one four times as big) and compared with the code of the day before over some 13,000 requests, failing saves included: identical. Typical durations on production before / after: profile 743 / 0.7 ms, News 6,160 / 105 ms, friend sync 716 / 21 ms.
- **The web client:** its search loaded every shop tab again at each pause in typing (314 of 336 loads of the largest tab in ten minutes were its own). The owner passed a request to its agent, which changed it (`d216a16`).

**State.**
- **Production:** code `8124751`, schema v16, public sign-ups open. Never deploy, restart or touch the database without the owner's go. **Waiting for a deploy (ask the owner):** `fd197fd`, a small follow-up: aids of deleted avatars are remembered (`goneAids`), which was most of what was left of News and the friend sync (for a player with 50 alerts from deleted avatars, at 20,000 accounts: News 16.8 to 0.24 ms). No schema step, config or asset change; `cherry-deploy --rollback` alone goes back. All replies compared with `e1c4724` are identical.
- **Rollback:** `cherry-deploy --rollback` alone returns to `184d253` (rehearsed; the slow requests are back, no data is lost). Going behind the refund of `68ef59c` needs its database copy: AGENTS "Going back".
- **A player says "my items are gone / why did I get Gems?":** the species refund of 2026-12-29 (`68ef59c`): items of the other species were removed and paid back in Gems (`species:refund:<n>` in the ledger on `/players/{id}`); gifts were removed at 0 Gems.
- **Repo:** `main` = `origin/main`, CI green. 9 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified without any content difference (line endings): stage named paths only.
- **Backups:** the next weekly B2 run is Monday 2027-01-04.
- **Asset export base:** AGENTS "Production", last line.

**Next:**
0. **The evening of 2026-12-30 changed how nearly every social request reads its data.** The host notes' last lines have the numbers. A player who sees wrong counts, a missing friend, post or comment: compare with the database first; test builds check the indexes at every use, production does not.
   **Watch the CPU:** `sar -u` for the evening peak of 2026-12-30 (about 22:00 to 01:00) and the days after it. Good: `%idle` stays above about 20 and `%steal` falls below about 10 and stays there (the limit is lifted). Bad: `%idle` near 0, then the lag is back.
   - **If it is still tight,** take a new profile first (`perf`): every cost named on 2026-12-30 was worked on that evening, and no player request walks the whole server any more (AGENTS code map, "Rows of one avatar or post").
   - **Look for freezes, not only averages:** a gap of a second or more in which no `/v4/` request finishes, while `/img/read/` files still do, means that something holds `store.AccountsMu`; the holder is the request that started just before the gap and ends first after it. Still slow in busy moments: `noti/lists` (typically 0.3 to 0.6 s), the Gift Shop list (0.6 s), `sync/friends`. The index for whispers by receiver came with `9a3fe42`, the lookup that makes profiles and friend checks independent of the server's size with the commit after it.
   - **Check the first shop opens after 05:00 host time** (06:00 JST): new deals show, and the first list of each tab is slow once at most.
   - **Strawberry `d216a16` (live 2026-12-30 ~17:32, its own agent)** keeps shop tabs in the browser instead of loading all of them at every search. **A browser tab opened before that runs the old code until the player reloads the page** (owner), so the web client's `shop/fashion/itemlist` count falls slowly; do not call the change broken because of it. Nobody has tried it signed in on production.
   **No phone has confirmed `68ef59c`, `35f4833` or `d31e6fe`:**
   - **Species separation & refund (`d31e6fe` + `68ef59c`):** Closet of a refunded player (clean inventory, updated Gems balance), outfit save there, Gift Shop as a human and as an animal, gacha pull as an animal. **Offered, not decided:** animal clothes for the Boss Coin office, Ride Point shop, spins and Atelier (animals find no clothes of their own there; the Atelier lists its four human garments to them and refuses to make them).
   - **Shared links, Diary profile pictures & staff search (`35f4833` + `d0d0c50`, live since 16:22 with `links.web-url` set):** watch for `POST /lineplay/p/upload.nhn` 200 → `POST /v4/profile/image` 200, square big/thumbnail Diary profile pictures on a phone, `avatar/generatelink` 200, and staff header search / Chat page "Search older messages" (`chat.js`) in a browser.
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
- **No Hearts for Diary profile pictures; Guestbook "Write Back" stays as-is** (owner, 2026-12-29; REFERENCE "Diary profile pictures", "Guestbook Write Back and Reply").
- **Kept Guestbook outfits:** older entries follow the current outfit; do not backfill them.
- **Slow shops after the Froggie items:** only if a player reports it. Ask for the phone, the avatar type and the seconds, and look at the `itemlist/FACC|MACC|AACC` durations (24,585 rows for humans, 26,862 for animals; 0.3–0.8 s on the server until 2026-12-30, kept ready since `1b313ec`).
- **Selling incomplete items: refused.** "I refuse to serve anything incomplete." The importer's rules stay, the dye mask rule included (DATASET.md §3).
- **An automated third-party service** (hosted on Vercel, User-Agent `LINEPLAY/…`) creates and deletes avatars to send Hearts and polls News. Leave it out of statistics (`X-Vercel-Id`): most sign-ins and avatar hearts in the logs are its own.
- **The image filter's switch to "Block"** (2026-12-08). Photos waiting for their first check at the switch are judged under Block; photos that Watch mode flagged stay. A refused photo shows "Failed to register photo. Please register again." plus the banner. "Wait for an answer" should stay at 5 s; 429s in the lines `cherry: image filter …` mean that "Photos a minute" is too high.
- **Raspberry's build `708346a`** (no more endless spinner in the Fashion Shop and Room Edit). An older app keeps the problem: ask for the build first when a player reports it.

**Open items (ask the owner what comes first):**
1. **Connection limits:** one address may hold 2,048 connections; the busiest one had 86 at 03:00. Count them on a normal evening (`ss -Htn state established`, grouped by peer address, masked), then propose a lower value: carrier networks share addresses, and a client opens up to 33 connections.
2. **Not device-tested, live:** the changes of 20:15 and 23:05 on 2026-12-27, of 01:28 and 03:31 on 2026-12-28 and of 14:18, 16:22 and 21:28 on 2026-12-29 (the staff pages of `e1c4724` were checked through the database and the log, not in a browser), "Worn items" and Style Magazine, gifts to non-friends, preset pictures, the hidden mail alerts, `7a37812` (lost login), `aa7d027` (Garden recycling), the image filter fixes and session port limits of `a675a87`.
3. **A player says uploads fail:** look at their picture storage first (100 MiB each). Deleting photos frees nothing; the owner can raise "Picture storage per player" or delete photos from the Recycle Bin for good.
4. **The host's CPU limit:** automatic, after sustained high use; the provider says it cannot be lifted by hand and gives no numbers. The owner does not want to write to them again for now. A bigger plan may have the same policy: ask for the numbers before one is bought.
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
- **What costs the CPU time:** `perf record -F 99 -g -p <pid> -o <file in /home/cherry/logs> -- sleep 12`, then `perf report -i <file> --children -g none --stdio` (the binary has its symbols); delete the file. Durations per route are in the `REQ` lines. Under a CPU shortage every route looks slow, so the durations show the queue and only the profile shows the cause.
- **A change to a kept shop value** (`economy/shopmemo.go`): a test that edits an operator file in place must call `dropShopMemo()`.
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
