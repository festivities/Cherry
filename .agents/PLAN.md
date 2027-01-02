# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2027-01-02 (Claude Code, main agent; handoff accepted, 3,531 grey diary pictures repaired in the database, `70d56d3` still live)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### HANDOFF INITIATED — 2027-01-01 ~05:25 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block and AGENTS.md, append **HANDOFF ACCEPTED** below it, then look at the host's CPU limit (first item of "To do"). Nothing waits for a deploy. Dated work today: New York's midnight at **13:00 on 2027-01-01** (host clock `+08:00`). The last pair is in HISTORY: "handoff pair 2027-01-01 ~01:20 → ~01:55".

**State (read on the host between 04:47 and 05:21):**
- **Production:** **`70d56d3`** since 2027-01-01 05:19 (`bddae1d` from 04:42), schema v16, NRestarts 0, public sign-ups open. `main` is ahead by documents only. CI is green for both. The owner's goes for these two deploys are used up: never deploy, restart or touch the database without a new one.
- **New since `9409d82`:** the MENU's cells and order in `menu.json`, live at once (`70d56d3`); room chores and cravings (REFERENCE "Room chores"; `chores.json`), and five other live documents with linked checks (AGENTS code map, `internal/opdata`). Players did 15 chores in the first 2.5 minutes, none refused, 0 5xx/429/panics.
- **Rewards of the chores (owner):** 250 Gems for each of 20 cleanings and 20 waterings a day, 5,000 for one craving a day, so at most 15,000 a player a day. The "+250 Gems" / "+5,000 Gems" banner is ours and stays (the client has number pictures only for 5, 10, 60, 110 and 300).
- **Published documents:** `bannedwords.json` v2, `countdown.json` v3 (`enabled`, all 20 Squares listed), `gacha.json` v1, `official.json` v2, `pets.json` v278, `prices.json` v1, all in force. **`squares.json` must stay unpublished until 2027-01-06:** it is live at once now, and none of its stored versions but v3 (draft) and v4 (retired) has the New Year map. `calendars`, `gathering`, `fishing`, `prices` are safe to publish again: a version another document could not load beside is refused.
- **Owner's temporary setting:** `square.room-cap` 60 (default 20), theirs to change.
- **Players see freezes since about 04:45. Most likely cause: UniHost's CPU limit (an inference, not proven):** `%steal` 19 before the deploy, 56 from 04:50, 52 to 59 at 05:05, with Cherry's own use the lowest of the night (user 7 %). Requests of 1 s and more: about 40 per five minutes before, 400 to 850 after; longest freezes 9 s (04:49) and 19 s (05:00, also the new game day, when every shop list is built again; 5 s the day before). Saves hold the accounts lock while they wait for CPU. The old build had the same after its restarts, only shorter (3 s on 2026-12-31 22:52), and a profile shows nothing of the new code. The build, the start and this session's log searches were CPU bursts. After the second restart (3 min down) 778 of the first 5,258 requests took 1 s or more, `%steal` 55.
- **Repo:** 9 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified (line endings only): stage named paths only.
- **This PC:** AVD Raspberry (`emulator-5559`) was started for the owner and is still running. Its stock app `jp.naver.lineplay.android` holds a test login of a deleted throwaway server; the redirect is undone. No server, subagent, background job, IDA lease or IDB copy of this session is left.
- **Rollback:** `cherry-deploy --rollback` returns to `bddae1d` and loses nothing.
- **Backups:** the next weekly B2 run is Monday 2027-01-04. **Asset export base:** AGENTS "Production", last line.

**To do, in order:**
0. **CPU limit first:** `sar -u | tail -5` (cheap). `%steal` was 55 at 05:20. If it is still over 40 hours after the last restart, tell the owner: only less use or a bigger plan helps. **If `%steal` is low again and requests still stall, the inference was wrong:** then suspect `bddae1d` (chores save the account at every chore and new craving, under `store.AccountsMu`; five documents became hot), compare `cherry.save_ns_max` and `save_hist` in `/debug/vars`, and think of a rollback to `9409d82` (its binary is no longer `cherry.prev`: `cherry-deploy 9409d82`). While it is high: no whole-log searches on the host, no restart without need. A gentle build before a deploy (worked at 05:12, 4.5 min; the deploy then only restarts): `systemd-run --unit=cherry-prebuild-<commit> --collect -p CPUQuota=100% /bin/sh -c 'sudo -u cherry -H env GOMAXPROCS=1 /home/cherry/bin/cherry-build <commit> > /home/cherry/logs/prebuild-<commit>.log 2>&1'`.
1. **After 13:00:** `zcat -f cherry-20270101-12.log.gz cherry-20270101-13.log | grep "SQUARE countdown"` in `/var/log/cherry` must show `begin` (12:59:45), `firework` (13:00:00) and `end` (13:00:12) with `tz=-5` for each room. Then the billboard goes to status 2 ("HAPPY NEW YEAR! 2027") until the New Year map ends (`squares.json` season 12-27 to 01-05). A phone has not seen status 2 yet: ask the owner for a look. No restart within 5 minutes of 13:00.
2. **iPhone:** ask the owner whether one cleaning and one craving look right there (Android is seen, all four cravings).
3. **Room cap 100, if the owner tests it** (they want to know before the next New Year). The server coped with 100 in a synthetic test on the PC; real phones have been seen up to 60 only. Compare rooms by their size on entry, never one hour with another: after a midnight people simply leave. Baseline with cap 60, 23:30 to 01:04, per player-hour, for rooms of 1 to 20 / 21 to 40 / 41 to 60: all lost connections 4.9 / 5.5 / 6.2, of these back within 3 minutes (the likely crashes) 3.6 / 3.5 / 3.6, so no clear cost. Command, run in `/var/log/cherry` with the hours of the test (one line; prints no ids):
   ```sh
   nice zcat -f cherry-YYYYMMDD-HH.log.gz cherry-YYYYMMDD-HH.log | grep -aE "SQUARE (leave|relaystart)" | awk '{match($0,/aid=[0-9]+/);a=substr($0,RSTART,RLENGTH);split($1,d,"/");split($2,h,":");s=d[3]*86400+h[1]*3600+h[2]*60+h[3]} /relaystart/{match($0,/roster=[0-9]+/);r=substr($0,RSTART+7,RLENGTH-7)-1;if((a in L)&&s-L[a]<=180)k[Lb[a]]++;delete L[a];st[a]=s;B[a]=20*int(r/20)+20;next} (a in st){b=B[a];n[b]++;t[b]+=s-st[a];if(/reserve=true/){l[b]++;L[a]=s;Lb[a]=b}delete st[a]} END{for(b in n)printf "up to %d: leaves %d, hours %.1f, lost/h %.2f, back/h %.2f\n",b,n[b],t[b]/3600,l[b]*3600/t[b],k[b]*3600/t[b]}' | sort -k3n
   ```
4. **From 2027-01-06:** check that LINE City is back on its normal map; `squares.json` may be published again.
5. **Before the next New Year (December 2027):** the two pictures in `data/newyear/` say 2027 and need new ones (`data/newyear/README.md`); the countdown's year moves on by itself from July.

**Changelog:** the owner got one on 2027-01-01 for everything after `6fc452e` up to `bddae1d`. The next one starts after `bddae1d`. **Live MENU document (`70d56d3`, 2027-01-01, the owner's wish):** `menu.json` has the MENU's cells in order (`menu`) and is live at once (REFERENCE "Home menu"); nothing changes for players until somebody edits it.

**Afterwards:**
1. Watch `sar -u` and look for `/v4/` stalls; the first Delete Avatar of an avatar at least 3 days old since `8124751` should show its chat on the staff page.
2. **Deferred by the owner, do not start unasked:** Fashionistas Unite! (REFERENCE "Home menu"); the 64 original landscapes not offered (REFERENCE "Garden landscapes"); decor thumbnails `composeRoomDP`; pushes to a closed app (REFERENCE "Notifications"); `miaw-recordings-20240517` (leave alone).
3. **Offered, not decided:** the strip of round event icons (`eventIconList`); animal clothes for the Boss Coin office, Ride Point shop, spins and Atelier; a minimum avatar size for fitted Guestbook pictures (`a22fc98`).
4. `PUT setting/sound/<true|false>` has no route (404): not reported by a player.
5. No phone has confirmed `68ef59c`, `35f4833`, `d31e6fe`, `fadd76f`, `5440664`, `56036b2`, `6fc452e`, `b92db51` or `0368413`.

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
5. **Copies on the host to delete, ask the owner first:** `backup-pre-p2p6-20261206/`, `backup-pre-qbe1-20261206/`, `backup-pre-froggie-20261227/` (140 MB, due ~2027-01-03), `backup-pre-e62a32a-20261208/` (3.2 GB), `backup-pre-68ef59c-20261229/` (5.2 GB), `backup-pre-diaryfix-20270102-1833/` (5.8 GB; holds the undo of the link repair).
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

### HANDOFF ACCEPTED — 2027-01-02 ~18:40 host time (Claude Code, main agent; the owner asked for main-agent-only work)

- **Grey pictures in the Diary and Today's Best (the owner and three player reports): fixed.** Not a regression of Cherry: Strawberry wrote the picture link with `oid` last, which the game app cannot read (REFERENCE "Photo contract", "The link's form"). Strawberry's fix `df1b041` is live since 2027-01-02 18:30:55 (its bridge also rewrites the old form). The owner did not want a change in Cherry and had the posts repaired by hand instead: 3,531 links, with Cherry stopped (18:33:24, listening 18:36:20). **No phone has confirmed it yet: ask the owner.**
- **State:** still `70d56d3`, started 2027-01-02 18:34:22, NRestarts 0, 0 5xx/429/panics in the first minutes; published documents as in the block above, `squares.json` unpublished.
- **CPU limit (item 0 of "To do"): still on.** `%steal` 32 on average and 39 to 49 in the evening of 2027-01-02, 37 hours after the last restart; `cherry.save_ns_max` was 5.6 s.
- Not done in this session: items 1 to 3 of "To do".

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
