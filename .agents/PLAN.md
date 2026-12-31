# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2027-01-01 (Claude Code, main agent; handoff accepted, live documents built and not deployed, New York's midnight at 13:00 is next)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### HANDOFF INITIATED — 2027-01-01 ~01:20 host time (Claude Code, main agent → next session without context)

**Resume here.** Nothing is broken and nothing is waiting for a deploy. Read this block and AGENTS.md, append **HANDOFF ACCEPTED** below it, then see what time it is (host clock `+08:00`): the only dated work is New York's midnight at **13:00 on 2027-01-01**, and the owner's changes about an hour later. The last pair is in HISTORY: "handoff pair 2026-12-31 ~22:21 → ~22:23" (blank countdown billboard: cause, fix, two restarts).

**State (read on the host at 01:17):**
- **Production:** **`9409d82`** since 2026-12-31 22:40, restarted 22:43, schema v16, NRestarts 0, public sign-ups open. `main` is ahead by documents only. CI is green for `ec03b97`, `9409d82`, `e67cb77` and `7d3294e`. Never deploy, restart or touch the database without the owner's explicit go; the goes and the CI waiver of 2026-12-31 are used up.
- **Countdown:** Tokyo, Taipei and Bangkok went out on time in every open LINE City room (`begin` 15 s before, `firework` on the hour, `end` 12 s after), no errors. The billboard's timers were seen on the owner's phone (22:46). **The 2027 pictures have not been seen on a phone**; the server delivers them byte for byte.
- **Owner's temporary settings, kept on purpose until about 14:00 on 2027-01-01:** `countdown.json` v1 is published with `listed_squares` = LINE City only; `square.room-cap` is 60 (default 20). Do not suggest changing them before then.
- **Published documents:** `bannedwords.json` v2, `countdown.json` v1, `gacha.json` v1, `official.json` v2, `pets.json` v278, `prices.json` v1, all already in force. **`squares.json` must stay unpublished until 2027-01-06:** v1 to v4 are stored and only v3 (draft) and v4 (retired) have the New Year map; any other would take it away at the next restart.
- **Strawberry is done:** `5d12341` is live since 22:52:21 (the owner's go, by its own agent) and reads the countdown from the race pole's NPC. Not tested signed in on the live site or on a phone. That repo is read-only from here.
- **Load at 01:00:** `%steal` 42 to 45 (UniHost's limit), idle 37 to 40 %, 5 of 16 GB, no 5xx or panics; 710 sessions at 00:00.
- **Repo:** 9 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified (line endings only): stage named paths only.
- **Nothing is left running:** no subagent, background job, IDA lease, IDB copy of this session or scratch file on the host. The owner wanted all of this work done by the main agent.
- **Rollback:** `cherry-deploy --rollback` returns to `0368413` (black billboard, Ride Point bubble, "2024"); nothing is lost.
- **Backups:** the next weekly B2 run is Monday 2027-01-04. **Asset export base:** AGENTS "Production", last line.

**To do, in order:**
1. **After 13:00:** `zcat -f cherry-20270101-12.log.gz cherry-20270101-13.log | grep "SQUARE countdown"` in `/var/log/cherry` must show `begin` (12:59:45), `firework` (13:00:00) and `end` (13:00:12) with `tz=-5` for each room. Then the billboard goes to status 2 ("HAPPY NEW YEAR! 2027") and stays there until the New Year map ends (`squares.json` season 12-27 to 01-05). A phone has not seen status 2 yet: ask the owner for a look. No restart within 5 minutes of 13:00.
2. **About 14:00, the owner does it:** empty `listed_squares` (hot, shows every Square again) and choose the room cap. A lower cap does not empty full rooms.
3. **Room cap 100, if the owner tests it** (they want to know before the next New Year). The server coped with 100 in a synthetic test on the PC; real phones have been seen up to 60 only. Compare rooms by their size on entry, never one hour with another: after a midnight people simply leave. Baseline with cap 60, 23:30 to 01:04, per player-hour, for rooms of 1 to 20 / 21 to 40 / 41 to 60: all lost connections 4.9 / 5.5 / 6.2, of these back within 3 minutes (the likely crashes) 3.6 / 3.5 / 3.6, so no clear cost. Command, run in `/var/log/cherry` with the hours of the test (one line; prints no ids):
   ```sh
   nice zcat -f cherry-YYYYMMDD-HH.log.gz cherry-YYYYMMDD-HH.log | grep -aE "SQUARE (leave|relaystart)" | awk '{match($0,/aid=[0-9]+/);a=substr($0,RSTART,RLENGTH);split($1,d,"/");split($2,h,":");s=d[3]*86400+h[1]*3600+h[2]*60+h[3]} /relaystart/{match($0,/roster=[0-9]+/);r=substr($0,RSTART+7,RLENGTH-7)-1;if((a in L)&&s-L[a]<=180)k[Lb[a]]++;delete L[a];st[a]=s;B[a]=20*int(r/20)+20;next} (a in st){b=B[a];n[b]++;t[b]+=s-st[a];if(/reserve=true/){l[b]++;L[a]=s;Lb[a]=b}delete st[a]} END{for(b in n)printf "up to %d: leaves %d, hours %.1f, lost/h %.2f, back/h %.2f\n",b,n[b],t[b]/3600,l[b]*3600/t[b],k[b]*3600/t[b]}' | sort -k3n
   ```
4. **From 2027-01-06:** check that LINE City is back on its normal map; `squares.json` may be published again.
5. **Before the next New Year (December 2027):** the two pictures in `data/newyear/` say 2027 and need new ones (`data/newyear/README.md`); the countdown's year moves on by itself from July.

**Afterwards:**
1. Watch `sar -u`: `%steal` was 40 at 20:08 and 16 at 20:28 (UniHost's CPU limit), and look for `/v4/` stalls; the first Delete Avatar of an avatar at least 3 days old since `8124751` should show its chat on the staff page.
2. **Deferred by the owner, do not start unasked:** Fashionistas Unite! (REFERENCE "Home menu"); the 64 original landscapes not offered (REFERENCE "Garden landscapes"); decor thumbnails `composeRoomDP`; pushes to a closed app (REFERENCE "Notifications"); `miaw-recordings-20240517` (leave alone).
3. **Offered, not decided:** the strip of round event icons (`eventIconList`); animal clothes for the Boss Coin office, Ride Point shop, spins and Atelier; a minimum avatar size for fitted Guestbook pictures (`a22fc98`).
4. `PUT setting/sound/<true|false>` has no route (404): not reported by a player.
5. No phone has confirmed `68ef59c`, `35f4833`, `d31e6fe`, `fadd76f`, `5440664`, `56036b2`, `6fc452e`, `b92db51` or `0368413`. The billboard of `9409d82` is confirmed (owner, 2026-12-31 22:46).

### HANDOFF ACCEPTED — 2027-01-01 ~01:55 host time (Claude Code, main agent)

**State correction:** `countdown.json` **v3** is published since 01:54:15 (`enabled` true, `listed_squares` empty; the owner did it, log: `themelist squares=20`), so step 2's list part is done and New York's countdown runs. v2 (01:47, `enabled` false) had left the list at one Square: `enabled` switches only the countdown, never the list filter. **Room chores, built and device-tested 2027-01-01, not deployed (`7b33df1`; REFERENCE "Room chores"):** cleaning and watering, 250 Gems each, 20 of each a day (owner: at most 10,000 a day for both, not all of it at the end), and one craving a day for 5,000; amounts in `chores.json` (hot). Passed on AVD Raspberry with the stock client against an isolated server, `goal` 2, with the first amounts (5,000 for every single one, cravings a minute apart; TESTING "Stock client against an isolated server"): broom, drop and craving icons, the thought bubble (also in a friend's room), the walk, the poses (sitting and lying, about a second), the Gem over the avatar, the banner, the Gem counter, the popup at the goal, no icons after it, both quest rows. All four cravings seen; the last run had 250 Gems a chore. Still open: iOS, after the deploy (the owner's iPhone). An older build drops the counts and the craving (`chores` in the account JSON) of accounts it saves; nothing else is lost.

**Built 2027-01-01, not deployed (owner: deploy from 2027-01-06, on their go):** `prices.json`, `gacha.json`, `news.json`, `popups.json` and `squares.json` are live at once; the publish check also compares linked documents, and a start no longer stops on a published version another document cannot load beside (AGENTS code map, `internal/opdata`). Until that build runs, do not publish `calendars.json`, `gathering.json` or `fishing.json`: production accepts one that breaks `exchange.json`, `rewards.json`, `atelier.json`, `butlers.json` or `fishboss.json`, and then does not start again. The same holds for a `prices.json` with much higher prices (`spin.json`) or without a clothing category. No schema, config or asset change; `cherry-deploy --rollback` alone works.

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
