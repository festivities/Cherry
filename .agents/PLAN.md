# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2027-01-01 ~01:10 (Claude Code, main agent; Tokyo, Taipei and Bangkok countdowns done, Square cap 60 measured)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### Current state — 2027-01-01 ~01:10 host time (Claude Code, main agent; no handoff open)

The last pair is in HISTORY: "handoff pair 2026-12-31 ~22:21 → ~22:23" (blank countdown billboard: cause, fix, two restarts).

- **Production:** **`9409d82`** since 2026-12-31 22:40, restarted 22:43 (`squares.json`, below), schema v16, public sign-ups open. Never deploy, restart or touch the database without the owner's explicit go. The owner waived the CI wait for this session only.
- **The billboard works on the owner's phone** (22:46). Tokyo, Taipei and Bangkok went out on time in every open LINE City room (`begin` 15 s before, `firework` on the hour, `end` 12 s after), no errors.
- **Still to watch:** New York, 13:00 on 2027-01-01: `grep "SQUARE countdown"` in the hour's log must show `begin`, `firework` and `end` per room (`begin` is in the hour before); then the billboard goes to status 2 ("HAPPY NEW YEAR! 2027"). No restart within 5 minutes of a midnight.
- **`squares.json` must stay unpublished until 2027-01-06:** v1 to v4 are stored; only v3 (draft) and v4 (retired) have the New Year map.
- **Temporary settings of the owner:** `listed_squares` = LINE City only (empty it to show every Square, hot); `square.room-cap` 60 (20 normally), rooms peaked at 57 to 60.
- **Load at 01:00:** 710 sessions at 00:00, `%steal` 42 to 45 (UniHost's limit), idle 37 to 40 %, no 5xx or panics.
- **Square cap 60, measured 23:30 to 01:04:** players who lost the connection and came back within 3 minutes were 3.6 per player-hour in rooms entered at 1 to 20 players, 3.5 at 21 to 40 and 3.6 at 41 to 60: no cost seen. All lost connections were 4.9, 5.5 and 6.2 per player-hour. 100 is untested with real phones; the owner wants to try it before the next New Year.
- **Strawberry** (`85ae734`, not deployed) must read the event from the pole's NPC and draw on 122003358; the owner has the prompt.
- **Rollback:** `cherry-deploy --rollback` returns to `0368413` (black billboard, Ride Point bubble, "2024"); nothing is lost.
- **Repo:** 9 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified (line endings only): stage named paths only.
- **Backups:** the next weekly B2 run is Monday 2027-01-04. **Asset export base:** AGENTS "Production", last line.

**Next after tonight:**
1. Watch `sar -u`: `%steal` was 40 at 20:08 and 16 at 20:28 (UniHost's CPU limit), and look for `/v4/` stalls; the first Delete Avatar of an avatar at least 3 days old since `8124751` should show its chat on the staff page.
2. **Deferred by the owner, do not start unasked:** Fashionistas Unite! (REFERENCE "Home menu"); the 64 original landscapes not offered (REFERENCE "Garden landscapes"); decor thumbnails `composeRoomDP`; pushes to a closed app (REFERENCE "Notifications"); `miaw-recordings-20240517` (leave alone).
3. **Offered, not decided:** the strip of round event icons (`eventIconList`); animal clothes for the Boss Coin office, Ride Point shop, spins and Atelier; a minimum avatar size for fitted Guestbook pictures (`a22fc98`).
4. `PUT setting/sound/<true|false>` has no route (404): not reported by a player.
5. No phone has confirmed `68ef59c`, `35f4833`, `d31e6fe`, `fadd76f`, `5440664`, `56036b2`, `6fc452e`, `b92db51` or `0368413`. The billboard of `9409d82` is confirmed (owner, 2026-12-31 22:46).

**Closed by the owner. Do not bring these up; the facts are only for a player report or a question:**
- **No Hearts for Diary profile pictures; Guestbook "Write Back" stays as-is** (owner, 2026-12-29; REFERENCE "Diary profile pictures", "Guestbook Write Back and Reply").
- **Kept Guestbook outfits:** older entries follow the current outfit; do not backfill them.
- **Slow shops after the Froggie items:** only if a player reports it (kept ready since `1b313ec`).
- **Selling incomplete items: refused.** The importer's rules stay, the dye mask rule included (DATASET.md §3).
- **An automated third-party service** (hosted on Vercel, User-Agent `LINEPLAY/…`) creates and deletes avatars to send Hearts and polls News. Leave it out of statistics (`X-Vercel-Id`).
- **The image filter's switch to "Block"** (2026-12-08). "Wait for an answer" stays at 5 s.
- **Raspberry's build `708346a`** (no more endless spinner in Fashion Shop and Room Edit).
- **Geo-country lookup 5-minute delay:** keep as-is (owner, 2026-12-31).

**Open items (ask the owner what comes first):**
1. **Connection limits:** measure evening per-IP established counts (`ss -Htn state established`, masked) before proposing a lower cap than 2,048.
2. **Not device-tested, live:** changes from 2026-12-27..2026-12-30 (plus everything in `b92db51`).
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
