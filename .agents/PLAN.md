# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-08 ~03:50 (Claude Code, main agent; handoff accepted, everything since `0e0d8ab` reviewed, filter and session port fixes on `main`, not deployed)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-12-07 ~15:00 → 2026-12-07 ~19:00 (section "From PLAN.md — handoff pair 2026-12-07 ~15:00 → 2026-12-07 ~19:00": shop, room edit and gift reports, Raspberry's lookup fix, Recycle Bin, image filter), the one before 2026-12-07 ~07:15 → 2026-12-07 ~12:50 (section "From PLAN.md — handoff pair 2026-12-07 ~07:15 → 2026-12-07 ~12:50": production in East Asia, the Germany VPS wiped, the shop/recycle report and its two fixes), the one before 2026-12-06 ~21:50 → 2026-12-07 ~00:40 (section "From PLAN.md — handoff pair 2026-12-06 ~21:50 → 2026-12-07 ~00:40": P2–P6 live, a first-launch report, the VPS move under consideration), the one before 2026-12-06 ~17:16 → 2026-12-06 ~18:00 (section "From PLAN.md — handoff pair 2026-12-06 ~17:16 → 2026-12-06 ~18:00": P2–P6 review with the spin fix, player reports, optimizations built and undone, P2–P6 deployed as `7739142`), the one before 2026-12-06 ~14:40 → 2026-12-06 ~17:08 (section "From PLAN.md — handoff pair 2026-12-06 ~14:40 → 2026-12-06 ~17:08": Raspberry `/notice/` closed, P6, P2, P3+P4, P5 all implemented and CI green), the one before 2026-12-05 ~05:30 → 2026-12-06 (section "From PLAN.md — handoff pair 2026-12-05 ~05:30 → 2026-12-06": qbe integrated, `cherry-assets export`, qbe assets live in production), the one before 2026-12-05 ~04:20 → 2026-12-05 ~05:18 (VPS 100→140 GB resize reboot, CDN `server.hostnames` + Cloudflare Full (strict)).

### HANDOFF INITIATED — 2026-12-08 ~01:10 host time (Claude Code, main agent → next session without context)

**Resume here.** Read this block, AGENTS.md (Policies, Workflow, Production, code map), CONTRACT.md §10 (newest entries) and Raspberry's `.agents\CONTRACT.md` "Requests to Cherry" (read-only). Then verify `git log -1` (this docs commit), `git status` and that `main` = `origin/main`, and append **HANDOFF ACCEPTED**.
- No subagent, background job, IDA lease or device task is active.
- The previous pair is in HISTORY: "handoff pair 2026-12-07 ~15:00 → 2026-12-07 ~19:00" (evidence behind the player reports; its "not deployed" remarks are outdated).

**What this session did. Everything is live: `e62a32a`, deployed 2026-12-08 00:50 on the owner's go.**
- **Player reports of 2026-12-07:**
  - **Gifts to non-friends** work; a blocked sender's message is hidden (REFERENCE "Home menu", Gift Shop).
  - **Room preset pictures** load when the client leaves `ctime` out (REFERENCE "Quick-pick presets").
  - **Endless spinner in the Fashion Shop and Room Edit:** the client's one-thread API queue is full of item-name lookups. Fixed in the client by Raspberry `708346a`, reviewed and accepted (CONTRACT §10). Players need the new app.
  - **Gift rows overlapping in What's NEW:** mail alerts stay out of the Bell list and its badges (`web` `hiddenAlert`).
- **Staff panel (owner requests):** report photos, a page per diary entry with all comments and earlier versions, Recycle Bin, live Photos pages, removals return to the filtered page, countries from country.is only, moderators publish and roll back documents. AGENTS code map "Recycle Bin", "Country lookup", Staff roles.
- **Image filter** (OpenAI `omni-moderation`) for the photos players choose. AGENTS code map "Image filter", REFERENCE "Refusing a photo".

**State.**
- **Production:** `e62a32a`, schema **v16**, public sign-ups open. Never deploy, restart or touch the database without the owner's go.
- **Rollback needs the database copy:** `cherry.prev` = `8ae1cdd` refuses schema 16. Stop Cherry, put `/var/lib/cherry/backup-pre-e62a32a-20261208/cherry.db` back, then `cherry-deploy --rollback`; everything since 00:50 is lost then. For a bug, prefer a fix forward.
- **The deploy:** 35 s down (built before the stop). Until 00:56: healthz ok, `NRestarts 0`, 0 5xx, 429, panics or refused connections; slowest save 104 ms; 717 sessions; no refused gift and no preset picture 400; the first country lookup placed 3,787 avatars; the bin had 9 entries, 7 comments, 12 earlier versions and 3 photos.
- **The image filter is on since 2026-12-08 01:14: "Watch only"**, older photos included, for sexual content and the three self-harm categories (the owner left both violence categories out). At 01:18: 52 checked, 0 flagged, 12,521 waiting (about 17 hours at half of 25 a minute). The owner's key is on the host and answers (200, 0.7 s). Advice given: "Watch only" for a day, then "Block"; replace the key at some point, because it was pasted in a chat.
- **Repo:** CI green for `e62a32a`; after it only this docs commit. 10 files under `internal/{admin,economy,lpn,store,thumbs}` show as modified by line ends only: stage named paths only.
- **Local dataset:** the next `cherry-assets export -base` is still `%TEMP%\opencode\cherry\p2p6-export-20261206\p2p6.tar.plan.tsv` (= production).

**Open items (ask the owner what comes first):**
1. **Image filter:**
   - **Client-made pictures go through it too (owner's question, 2026-12-08):** Avatar Pics (`imageTypeKind` `comic_shop`: 1,094 of the 1,957 photo posts of the last 3 days) and `circle_cap` use the same upload route as chosen photos (`obs`). The type is named only later, in the post, by the client, so skipping by it would open a way around the filter. The owner was advised to leave it. If it has to change: check the received bytes for the client's own render at upload, as `checkClientPicture` does for avatar pictures.
   - **Device check:** a refused photo must show "Failed to register photo. Please register again." plus the banner, in the diary editor, in an edit and for profile photos. The box is read from the client's code only. For a harmless test set one category to 1 % for a minute.
   - **Watch** Settings → Image filter (connection, waiting), the log lines `cherry: image filter …`, and the flagged photos for false alarms ("Not a problem: allow it"). Tokens per picture are undocumented: if 429s come, lower "Photos a minute" (25).
   - Offered, not answered: a Mailbox message beside the 2-second banner. The owner was told that players should know their photos are checked by OpenAI, and that minors, hate symbols and harassment are not detected in pictures.
2. **Raspberry's build `708346a`** (APK path in Raspberry's PLAN; the IPA still has to be built on the Mac): the owner releases it. When players have updated, measure the queue delay again with `qdelay.py` and `ssrate.py` (`%TEMP%\opencode\cherry\apiqueue-20261207\`, before: 19.6 % of ticks over 5 s late, 4.5 % over 30 s) and look at 429s and connections per address. Reporters: aids 38033, 7697, 31117. The older "recycling or buying doesn't load" report has probably the same cause [I].
3. **Not device-tested, live now:** gifts to non-friends, preset pictures, the hidden mail alerts, `7a37812` (lost login) and `aa7d027` (Garden recycling). A player report about one of them is the first device evidence.
4. **CPU steal on the host:** 14–18 % in the evening of 2026-12-07 with ~51–54 % idle at 22:00; ~10 % after midnight. No lag reports tied to it. Only the provider can change it: give the owner the `sar -u` numbers if evenings run short.
5. **Copies on the host to delete, ask the owner first:** `backup-pre-p2p6-20261206/` and `backup-pre-qbe1-20261206/` around 2026-12-13; `backup-pre-e62a32a-20261208/` (3.2 GB) after a few good days.
6. **Device check of the P2–P6 features on AVD Raspberry.** It signs in aid 10 and ends the owner's iPhone session: ask first. The Circle respawn after a skin change, the tw table in game language 14, the Square theme 12/13 "Invite Friend" quirk, one `diary*` Avatar Pic frame, the 21 completed pets.
7. **Offered to the owner, not asked for:** a Restore button in the Recycle Bin; guestbook entries in it.
8. **Carried:** the player reports of 2026-12-06 (owner undecided; large recycles may be faster with item 2); the B2 backup of Monday 2026-12-14 06:00; max players 1,500; the earlier backlog in HISTORY (2026-12-03 handoff).

**Practical notes:**
- **VPS work:** main-agent-only, through the host's own MCP tools (names in the private notes). Read `/home/cherry/AGENTS.md` there first and add a log line after every change:
  - other light services may share the host: keep Cherry's files in Cherry's own places, nothing in `/root`; job logs and scratch go to `/home/cherry/logs/` and are deleted afterwards;
  - single-line commands only; upload a script for anything longer; long jobs via `systemd-run`;
  - **mask player addresses:** `grep -v " REQ "` is not enough. `SESSION banner`, `SESSION superseded`, `OBS` and TLS handshake lines carry them too. Add `sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/IP/g'`;
  - a deploy with a schema change: `cherry-build <commit>` first, then stop, copy `cherry.db`, `cherry-deploy <commit>` in one script, so that only the copy (9 s) adds to the downtime.
- **404s are normal in bulk** (client-only routes such as `notice.json2`, `item/composite/multi/list`, `seasonpass/info/icon`): compare with the minutes before instead of counting.
- **Never feed Python a heredoc in Git Bash** (it hangs waiting on stdin; it happened again this session): write the script with the file tool and run it by path.
- **Staff page checks without a server:** a temporary test that writes `c.get(path).body` and `staticFiles` to a folder, then headless Edge `--screenshot`; for a script, a small fake server and `--dump-dom`.
- **Restoring a file from git:** `git show <rev>:<path> > <path>` keeps LF; `git checkout` would write CRLF here (core.autocrlf).

### HANDOFF ACCEPTED — 2026-12-08 ~02:40 host time (Claude Code, main agent)

- **Loaded:** AGENTS, PLAN, CONTRACT, DATASET, TESTING and JICAMA in full; REFERENCE by its changed sections; HISTORY by its three latest pairs. `main` = `origin/main` = `5fdd415`, CI green. The 10 files that show as modified have no content difference. The host was not looked at and nothing was deployed.
- **Review of `0e0d8ab..5fdd415` (owner's request, main agent only).** No private value or secret in the diff. Fixed on `main`, gate green, **NOT deployed**:
  - **Image filter, watch → block:** a photo flagged in Watch mode could still be posted in Block mode, because any stored result counted as settled. Now posting it anew is refused, without asking OpenAI again. **Deploy this before the owner switches to "Block".**
  - **Image filter, missing file:** a picture row without its file was tried again every 10 s for good, and 50 of them would have stopped the background check. It now gets the result "could not be checked".
  - **Staff pages** no longer say that a change needs a Discord sign-in in the last five minutes (that rule went on 2026-12-05).
- **Owner's decisions, 2026-12-08:**
  - **The filter does not act in retrospect.** Photos flagged in Watch mode stay where they are after the switch to "Block", and the entry or profile that shows them can still be edited. Recommended before the switch: staff go through Photos → Image filter "flagged" and remove the real ones. No bulk removal. **Switch only when Settings → Image filter shows 0 waiting:** with "older photos" ticked, the ones still waiting are checked under Block, and a flagged one is taken out of the game.
  - **Pictures in the Recycle Bin count towards the player's storage limit**, as `e62a32a` does. `54f5b65` changed that briefly and is undone on `main`; it was never deployed. If a player reports that uploads fail, look at their storage first.
- **Connection flood, 2026-12-08 02:35–03:00 (owner's question about 624 refused connections; host read-only, nothing changed there).** One address opened about 86,000 junk connections in bursts, one port after another (HTTPS, gateway, HTTPS, session), at most ~1,500 a second. The 624 are the ones over `limits.conns-per-address` (2,048), all at 02:35; no other refusal in the logs since 2026-12-04. No 5xx, CPU ~76–79 % idle, other players' disconnects as usual; no SSH attempt and only ordinary game and sign-in requests from it. An account plays from the same address; the owner decided to do nothing about it.
  - **Gap found and fixed on `main`, NOT deployed:** the session port never dropped a silent connection, so about 20 addresses could have held all 40,000 slots. Now 60 s for the hello and 10 min of silence until an account is bound; no limit afterwards (`lpn` `sessionHelloTTL`, `sessionPreAuthTTL`). **Do not shorten the second one to seconds:** 18 % of real logins come more than 5 s after the connect.
  - **If it happens again:** count per address and second from `refused remote=`, `TLS handshake error`, `OBS :10000 connect` and `SESSION connect` lines (mask addresses). A ban does not stop it, because it needs no login; a firewall rule for the address does, on the owner's go.

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
