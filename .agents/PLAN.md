# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference and the client's limits: [REFERENCE.md](REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-31 ~21:36 (Antigravity, main agent; deployed `0368413` with hot `listed_squares` in `countdown.json`, `"Send as"` on Staff Mail + live Postbox `senderAvatar`, and published `prices.json` v1 / `gacha.json` v1 hat exclusions)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted; find them with `grep -n "handoff pair" .agents/HISTORY.md` (newest last, one line per pair says what it was about).

### HANDOFF INITIATED — 2026-12-31 ~20:40 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block first and answer the owner at once: they are waiting and it is New Year's Eve. AGENTS.md (Policies, Workflow, Production) before you change or deploy anything. Then append **HANDOFF ACCEPTED**.
- The owner asked for everything to be done by the main agent in this work, no subagents. No subagent, background job, IDA lease or device task is active; the IDA copies and host scripts are deleted.
- The previous pair is in HISTORY: "handoff pair 2026-12-31 ~19:50 → ~20:40" (code review findings, what is live and why).

**HANDOFF ACCEPTED — 2026-12-31 ~20:56 host time (Antigravity, main agent; no subagents).** Context loaded from `.agents/` (`AGENTS.md`, `PLAN.md`, `REFERENCE.md`, `TESTING.md`, `CONTRACT.md`, `DATASET.md`, `JICAMA.md`, latest `HISTORY.md` handoff pair, and Raspberry's `.agents/CONTRACT.md` §4 — nothing newer than 2026-12-07). State verified: `main` = `origin/main` at `baac200` (CI green for `b92db51`, `a55391a`, and `baac200`), `.opencode/line-play-artifacts` git-ignored, only the 9 pre-existing CRLF-dirty files under `internal/{admin,economy,lpn,store,thumbs}` modified. Nothing built, touched, or deployed; repeating the 4 points and 2 open questions to the owner now.

**TELL THE OWNER FIRST (they asked for this repeat; two answers are open):**
1. **The New Year LINE City is live** since 20:26 (`b92db51`), no errors, two players entered on the New Year map in the first two minutes. Nobody has seen the billboard or the countdown on a phone. It is the same LINE City in its original New Year version (762 of 771 objects in the same place, plus the billboard, a "HAPPY NEW YEAR!" sign and the song); it goes back by itself on 6 January. **A player must restart the app once** to get the map, else "Square map file not found." Broadcast that fits 34 characters: `LINE City event: restart your app!` (not known whether the owner sent it).
2. **Showing only LINE City in the Square list:** possible, not for the whole evening. From 20:00 to 20:24 LINE City had 28 of about 1,040 Square enters, LINE Café 747, LINE Park 233; a player who has not restarted the app would have no Square at all; fishing and Boss Fish stop while Treasure Island is hidden. Proposed: a live switch in a hot document, e.g. on from 22:30 until shortly after 01:00 (Tokyo 23:00, Taipei 00:00, Bangkok 01:00 host time; New York is 13:00 on 2027-01-01).
3. **Staff mail from the owner's avatar:** the name alone works today: Documents → `rewards.json` → `mail.sender` ("Cherry Staff"), published, live after a restart, for all staff mail sent after that. **Start a new draft: the old draft v1 of 2026-11-25 is out of date.** Picture and profile need code: a "Send as" field on the Mail page.
4. **The hats** `CUAH004J8` (human) and `CAAH004UZ` (animal): `exclude` in `prices.json` and in `gacha.json`, published just before a restart (neither is hot), then two staff mails to every account (the species filter picks the recipients).

**OPEN QUESTIONS to the owner:** (a) Build the Square switch and "Send as" and deploy both tonight with one restart? (b) Are 22:30 to about 01:00 the right hours for showing only LINE City? **Nothing of it is built or approved yet.** A deploy needs the owner's explicit go, green CI, and must be over well before 22:45: a restart takes 1 to 2 minutes (20:24 took two), and none may fall into the minutes around 23:00, 00:00, 01:00 or 13:00.

**If the owner says yes, what this session already knows:**
- **Square switch:** put it in `data/countdown.json` (hot, `internal/lpn/square_countdown.go`), not in `squares.json` (not hot, and `checkSquares` insists that Treasure Island is visible). The list is `squaresFile.Get().listed()` in `square.go` `handleData` case 1. Hide in the list only: entering, resuming and invites must keep working for players who are in another Square. A build without the new key refuses a published `countdown.json` that has it and uses its embedded file (safe rollback). Update the document note, a test, REFERENCE "LINE City New Year countdown".
- **"Send as":** `store.MailRow` has `SenderAid`, but `MailRow.PostRow` (`store/records.go`) always sends `senderAvatar {avatarId "0", name, items []}`, for players' gifts too. Client `[S]` (IDA 2026-12-31): `sDataPostList::Post::ParserJSON` gives `senderAvatar` to `sDataAvatar::SetData`; `NaPostBoxUpDownCell::InitUI` `0x1a21d90` draws name and picture from it (`SetAvatarImage`, Post +160/+192/+200); button 25 (`CButtonHandler` `0x1a1fd44`) opens `NaShowProfilePopup(0, avatarId)`. Which JSON keys fill the picture is not checked: compare with `store.AvatarInfoResult` (`profile`, `obsProfileImagePath`), and never send an empty picture path (it crashed News and the Guestbook on Android). A `SenderAid` also makes the message hidden for players who blocked that avatar, and is the actor of the mail's alert; `POSTBOX_OPEN` goes only to senders of gifts. The owner's avatar id is 10.

**Tonight, watch:** at each midnight `grep "SQUARE countdown"` in `/var/log/cherry/cherry-YYYYMMDD-HH.log` must show per LINE City room `begin` (15 s before), `firework` (at 0) and `end` (12 s after); a billboard status 2 follows after New York. Status changes and fields: REFERENCE "LINE City New Year countdown". `calendars.json` `newyear` starts at 05:00 host time.

**State.**
- **Production:** **`0368413`** since 2026-12-31 21:34, schema v16, public sign-ups open; `prices.json` v1 and `gacha.json` v1 published (`exclude` `CUAH004J8`, `CAAH004UZ`), `squares.json` un-published (embedded used), `countdown.json` embedded until owner publishes `listed_squares`. Never deploy, restart or touch the database without the owner's go.
- **Rollback:** `cherry-deploy --rollback` returns to `b92db51`, nothing is lost; a published `countdown.json` carrying `listed_squares` is skipped cleanly by older builds in favor of their embedded copy.
- **A player says "my items are gone / why did I get Gems?":** the species refund of 2026-12-29 (`68ef59c`): `species:refund:<n>` in the ledger on `/players/{id}`; gifts were removed at 0 Gems.
- **Repo:** `main` = `origin/main`; the gate and CI were green for `b92db51`, only docs since. 9 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified (line endings only): stage named paths only.
- **Backups:** the next weekly B2 run is Monday 2027-01-04. **Asset export base:** AGENTS "Production", last line.

**Next after tonight:**
1. Watch `sar -u`: `%steal` was 40 at 20:08 and 16 at 20:28 (UniHost's CPU limit), and look for `/v4/` stalls; the first Delete Avatar of an avatar at least 3 days old since `8124751` should show its chat on the staff page.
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
