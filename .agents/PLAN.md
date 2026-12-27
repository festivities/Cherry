# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-27 ~20:45 (Claude Code, main agent; HANDOFF INITIATED; `6fc452e` is live: Diary visitors, pet hearts, player limits; the context files were cleaned up)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### HANDOFF INITIATED — 2026-12-27 ~20:45 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production, code map), the table "State of the requests" in CONTRACT.md §10 and anything newer in Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only). Asset work: DATASET.md too. Then verify `git log -1` (this docs commit), `git status` and that `main` = `origin/main`, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active.
- The previous pair is in HISTORY: "handoff pair 2026-12-27 ~17:25 → 2026-12-27 ~20:45".

**What this session did (all live since 2026-12-27 20:15, `6fc452e`, on the owner's go):**
- **The Diary's Total and Today count Diary visitors** (`efa9a51`), once per viewer per game day; they were Garden footprints before. REFERENCE "Diary visitors".
- **Hearts to pets work** (`cb256c1`; player report of 2026-12-10). Cherry never answered them, so the bubble over a pet in a room spun forever. Owner: hearts to one's own pets count, for the daily quest too. REFERENCE "Pet hearts".
- **Player limits on Owner Settings** (`6fc452e`): a player reached the hard-coded 200 guestbook entries a day by chatting. All seven limits are a live table now; the guestbook default is 1,000, the others are unchanged. REFERENCE "Player limits".
- **Two questions answered, nothing to change:** a player's "Temporary Network Error" at the Discord sign-in is Discord's own page (that text and logo are in no Cherry or Raspberry source); unanswered friend requests limit only the sender, never the receiver.
- **Context files cleaned up:** AGENTS.md went from 184 to 152 KB, REFERENCE.md from 328 to 305 KB. Everything taken out is verbatim in HISTORY "Docs revision 2026-12-27".
- **Checked on production until 20:24:** 437 sessions got the banner, 27 s from banner to listening, NRestarts 0, 0 5xx/429/panics/refused connections, 94 Diary visits counted correctly on top of the old numbers in the first two minutes, 9 pet hearts counted and 2 refused (each answered).

**State.**
- **Production:** code `6fc452e`, schema v16, public sign-ups open. Never deploy, restart or touch the database without the owner's go.
- **Rollback:** `cherry-deploy --rollback` returns to `a22fc98` and needs nothing else, but the older build drops the Diary visitor counts and pet heart counts of every account it saves. Builds older than `e62a32a` need the database copy (AGENTS "Going back").
- **Repo:** CI green for `6fc452e`; after it only docs. 10 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified without any content difference (line endings): stage named paths only.
- **Backups:** the next weekly B2 run is Monday 2026-12-28 06:00.
- **Asset export base:** AGENTS "Production", last line. The Froggie items are sold like all others, NPC-only parts included (owner).

**After the handoff (2026-12-27 night, main agent): four generated Garden landscapes replaced by their originals. Committed, NOT deployed.** REFERENCE "Garden landscapes". No asset export is needed: the four items are in production's bucket. A staff name given to one of the retired codes GULS0255K/L/M/O does not carry over. A rollback after the deploy hides the four landscapes from accounts saved meanwhile.
- **Offered; the owner deferred both (2026-12-27), also the deploy:** (a) the 64 original landscapes not offered yet (match to packs, fish spots, NPC tiles, names); (b) decor thumbnails: `composeRoomDP` (`thumbs/dpimage.go`) draws only the first layer, so many houses and workshops lack roofs and walls, and on a canvas cut to the sprite instead of 130x100. 115 decor items have both an original `dp.png` and sprites to calibrate against.

**Notifications (2026-12-27 night, main agent). Committed, NOT deployed (the owner: "Don't deploy").** REFERENCE "Notifications: what exists, settings, limits". Banners for every News alert, gifts, staff mail and pet hearts; the notification settings are kept and obeyed; the phone's own pet notices work again; staff notices reach players who switched notifications off.
- **First device check after a deploy:** Settings > Notifications shows the switches on, one switched off is still off after a restart; a comment's banner opens the post; a Broadcast reaches a player with notifications off (`treasure_world`/`IPC` is unproven on a device). Log: `SESSION push <catg> pType=<code> … sent=`.
- `PUT setting/sound/<true|false>` has no route either (404): the sound switch is probably not kept. Not looked into.

**Privacy, friends' Diary posts, Circle codes (2026-12-27 night, main agent; asked for by the owner). Committed, NOT deployed.** REFERENCE "Settings > Privacy".
- Circle codes read `ZA-1234-5678` now (the client's own sample): `economy.CircleCodeOf` works them out from the circle's id, nothing is migrated; the old numbers (`000012`) still find their circle.
- **First device check after a deploy:** Settings > Privacy keeps a change over a restart; a stranger's visit to a closed Garden ends in their own Garden with the banner and does not loop (`garden-room-enter refused` once, not again and again).
- **Deferred by the owner:** pushes to a closed app (REFERENCE "Notifications", last part).

**Next:**
1. **Raise two player limits? The owner's decision, on Owner Settings, no deploy needed.** Unanswered friend requests: four players are at 100, and because requests never expire and the sender cannot cancel them, they stay stuck; 300 was suggested. Friends: one player has 499 of 500; 1,000 was suggested. Offered, not asked for: at the friend limit Cherry could answer `errorCode` 19503 or 19504, for which the client has real texts (REFERENCE "Friend request refusals"); today the player reads "Network Error".
2. **No phone has confirmed the three changes of today yet.** Pet hearts: `heart sent aid=… to=pet:…` and `pet heart refused` lines; a refusal shows "Please try again later." Diary: `diary visit save` lines would be failed saves.
3. **Boss Fish on Android (`48ae3b7`, live since 17:19): the first Android catch closed normally** (18:41: the leave 22 s after the catch, then `SQUARE enter … theme=6` at once; before the fix 46 of 49 Android catches ended in an app restart). Look at a few more: a restart has `GARDEN leave` right before the boss leave. If one still gets stuck, start from `%TEMP%\opencode\cherry\boss-exit-20261227\`.
4. **`miaw-recordings-20240517` is new in the archive** (108 screen recordings of the original game, 2024-05-17; added by the owner on 2026-12-27, not mentioned to an agent yet). Ask the owner whether to survey it: it may settle questions that only had memories so far (did the original shrink large items in the Guestbook, what the Garden and the Diary looked like).
5. **Fitted Guestbook pictures are a trial** (`a22fc98`). With a full scene the avatar is less than half its old size. If players or the owner dislike that, offered and not decided: a minimum avatar size. To go back entirely, drop `avFit` and raise `avatarVersion`.
6. **"Worn items" and Style Magazine:** no word from a player yet. The client's own limits are in REFERENCE (same avatar type only, not on official accounts; a face says "not for sale").
7. **The Guestbook crash fix (`77a8f8d`) has no phone confirmation.** To judge it from the logs: the guestbook as the last request before the app starts again within 60 s, on Android, against the numbers in REFERENCE "News".
8. **A drawing looks wrong:** get the avatar id and compare with the app's own picture. The renderer is `internal/thumbs/avatar.go`; raise `avatarVersion` with every change. Working files: `%TEMP%\opencode\cherry\avatar-render-20261227\`.
9. News: if a reporter still crashes there, ask for the phone model and the time. The New Year season (01-01) brings the next News banner; Winter runs to 01-05.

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
2. **Not device-tested, live:** the three changes of today, "Worn items" and Style Magazine, gifts to non-friends, preset pictures, the hidden mail alerts, `7a37812` (lost login), `aa7d027` (Garden recycling), the image filter fixes and session port limits of `a675a87`.
3. **A player says uploads fail:** look at their picture storage first (100 MiB each). Deleting photos frees nothing; the owner can raise "Picture storage per player" or delete photos from the Recycle Bin for good.
4. **CPU steal on the host:** 14–18 % in the evening of 2026-12-07, 7.2 % on 2026-12-26 20:00–22:00 (72 % idle). No lag reports tied to it. Only the provider can change it: give the owner the `sar -u` numbers if evenings run short.
5. **Copies on the host to delete, ask the owner first:** `backup-pre-p2p6-20261206/`, `backup-pre-qbe1-20261206/` (both due since 2026-12-13), `backup-pre-froggie-20261227/` (140 MB, the rollback of the Froggie items; due about 2027-01-03), `backup-pre-e62a32a-20261208/` (3.2 GB). 151 GB are free, so nothing is urgent.
6. **Dyeable garments the server does not know:** `dyeFlagged` (`internal/economy/dye.go`) is a fixed list of 52 from 2026-11-23. Later donations brought more garments with part masks (e.g. `dress/235108554`), so their `dp_mask.png` answers 404 (the dye cell shows its warning icon, nothing breaks). 64 served garments had part masks before Froggie, 28 of them no original `dp_mask.png`; `thumbs.ServeDyeMask` composes one for a listed garment. Fix: scan the artsitem flags again and extend the list.
7. **Froggie leftovers:** 1,973 incomplete ids were left out; only a donation that completes them can bring them in. The banners (1,312 event popups in en/ko, 1,932 gacha pictures) are used nowhere.
8. **Device check of the 2026-12-06 features on AVD Raspberry.** It signs in aid 10 and ends the owner's iPhone session: ask first. The Circle respawn after a skin change, the tw table in game language 14, the Square theme 12/13 "Invite Friend" quirk, one `diary*` Avatar Pic frame, the 21 completed pets.
9. **A pet's owner gets a banner for a heart (2026-12-27, not deployed) but no News row** (`PET_HEART_RECEIVE`; the builder exists, nothing raises it). Check the client's cell for empty picture paths before ever sending the row (REFERENCE "News").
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
