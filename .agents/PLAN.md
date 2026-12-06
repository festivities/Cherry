# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-06 ~14:20 (Claude Code, main agent; qbe donation integrated: uploader root + export, assets live in production)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-12-05 ~04:20 → 2026-12-05 ~05:18 (section "From PLAN.md — handoff pair 2026-12-05 ~04:20 → 2026-12-05 ~05:18": VPS 100→140 GB resize reboot, CDN `server.hostnames` + Cloudflare Full (strict)), the one before 2026-12-05 02:55 → ~03:00 (review, deploy of `07e8c9a`, Raspberry review, AVD timing).

### HANDOFF INITIATED — 2026-12-05 ~05:30 host time (Antigravity, main agent → next session without context; the owner is leaving the session)

**Resume here.** Read this file's handoff, AGENTS.md, CONTRACT.md §10 (newest entries) and Raspberry's `D:\Dev\projects\Raspberry\.agents\CONTRACT.md` "Requests to Cherry" (read-only) for any reply. Verify `git log -1` (this docs commit), `git status` and that `main` = `origin/main`, then append **HANDOFF ACCEPTED**. No subagent, background job, IDA lease or device task is active. The previous pair (VPS 100→140 GB resize reboot, CDN `server.hostnames` + Cloudflare Full (strict)) is in HISTORY "From PLAN.md — handoff pair 2026-12-05 ~04:20 → 2026-12-05 ~05:18".

**State.**
- **Production (VPS in Europe; main-agent-only; private values only in `/home/cherry/AGENTS.md` and `%LOCALAPPDATA%\Cherry\deploy\vps.md`):** runs **`07e8c9a`** since 2026-12-05 03:18 host time (`cherry.prev` = `24839da`; `cherry-deploy --rollback` needs nothing else). Schema v14, local-folder bucket, `egress.json` off, **public sign-ups open**. Disk is now **140 GB** (`sda1` auto-expanded via `cloud-init` to 138.9G / 135G usable ext4, 17G used, 118G free / 13% used after the 05:22 provider dashboard reboot). The unit (`enabled`, `Restart=on-failure`) sets `GOMAXPROCS=8 GOMEMLIMIT=10GiB`, `CHERRY_STAFF_MONTHLY_OUTBOUND_TB=40` and `CHERRY_SERVER_TRUST_CLOUDFLARE=true` (environment, not `cherry.json`; backup `cherry.service.bak-pre-07e8c9a`). `/home/cherry/cherry.json` now includes the CDN hostname in `server.hostnames` (backup `cherry.json.bak-20261205-cdn`; existing key, rollback-safe). Cold boot after the VPS reboot took ~35 s (`05:22:48` → `05:23:23`); health at `05:28`: `/healthz` = `ok`, `NRestarts=0`, `cherry`, `cherry-backup.timer`, `certbot.timer`, `ufw` all `enabled` and `active`; 0 `5xx`/`429`/frame limits/panics/`conn_refused`/`rate_limited`/`auth_rate_limited`. B2 backup last taken 2026-12-05 03:17 (`weekly/cherry-20261204-191347Z.db.zst` + picture mirror).
- **Cloudflare CDN** (hostname, rules: private `vps.md`): SSL mode is now **`Full (strict)`** (switched by the owner at ~05:27 after Cherry presented the GTS wildcard certificate for the CDN SNI; verified live at 05:28: `HTTP/2 200 DYNAMIC` on `/notice/adr/checkresource2.json`, `HTTP/2 200 HIT` on `/garden/1908231803.mworldpack`, zero 526). Origin sends `public, max-age=31536000, immutable, no-transform` on assets and gzips `.plist`/lists with exact `Content-Length`.
- **Raspberry:** no reply yet in Raspberry's `CONTRACT.md` to the `2026-12-05 ~04:10` `/notice/` CDN request. **Owner, 2026-12-05: the Cherry session must not touch Raspberry's codebase any more; requests go through CONTRACT §10 only.** Earlier Android CDN distribution APK `%TEMP%\opencode\cherry\rb-cdn-20261205\linereplay-cdn-a\raspberry-lineplay-10.1.0.0.apk` (SHA-256 `b9cfeb39…4257`) lacks the `/notice/` fix; AVD Raspberry has it installed and signed in as aid 10.
- **Repo:** `main` pushed; code last changed in `69d9d0d` (gate green on `07e8c9a`, CI green); everything after is docs. **Working tree:** 11 pre-existing CRLF→LF-only files under `internal/{admin,economy,lpn,store,thumbs}`: never `git add -A`, stage named paths only.

**Open items (ask the owner what comes first):**
1. **CONTRACT §10 2026-12-05 ~04:10, open with Raspberry:** builds with `--cdn-host` send `notice.json2` through Cloudflare. The CDN hostname has AAAA records and the game host only an A record, so a player on IPv6 gets "Network Error" instead of the server-full popup (the notice is matched by the address `setInitConf` saw). Raspberry is asked to keep `/notice/` paths off the CDN. When a fixed build exists: a `notice.json2` request (404, so logged) must come from the device's own address, not a Cloudflare one. The APK `b9cfeb39…` lacks the fix; whether to distribute it meanwhile is the owner's call.
2. **Owner, optional:** Cloudflare → Purge Everything on the CDN hostname (about 10 pre-`69d9d0d` test files — e.g. `/garden/1908231803.mworldpack` still serving cached `cache-control: no-store` from `24839da`; harmless for the client).
3. **Watch once players run the CDN build:** cache hit ratio (Cloudflare dashboard, owner), Cherry's `static_reads` and bytes served falling, `429`s keyed by Cloudflare addresses (should stay 0 with `trust-cloudflare`), evening peak CPU (`sar`), the B2 weekly backup on Monday 06:00.
4. **Carried over:** max players 1,500, picture cap 20,000 MiB; qbe integration deferred; the earlier backlog in HISTORY (2026-12-03 handoff).

**Practical notes:** VPS work is main-agent-only as root through its SSH MCP tools: single-line commands only, `sftp-upload` for scripts, long jobs via `systemd-run`, no scratch files left on the host; log lines carry player addresses (filter before printing). Deploy recipe and gate: AGENTS "Workflow". Device tests: `cherry-tester` on AVD Raspberry; its agent rules forbid app-data resets (the main agent does them when the owner asks), and its screenshots outside LINE PLAY (Discord page, Android permission dialogs) need the brief's explicit permission. IDA: always a per-job copy of `%TEMP%\opencode\cherry\libgame.so.i64` (pristine 896,663,562 B, unchanged on 2026-12-05). `client-http-spec.md` §5 carries the 2026-12-05 correction (`_EndCall` compares with bytes received, so chunked and gzip replies are safe).

### HANDOFF ACCEPTED — 2026-12-06 (Claude Code, main agent; the owner asked for all work as the main agent this session)

- Read AGENTS, PLAN, DATASET, CONTRACT §10, the relevant HISTORY handoffs and the host notes. `main` = `origin/main` = `6a24163`; the 11 CRLF→LF-only files are still in the tree (stage named paths only). `.opencode/line-play-artifacts` has its 11 entries, still ignored (`.gitignore:35`). Production runs `07e8c9a` (`cherry.commit`); nothing was deployed, restarted or written on the host apart from two temporary listing files in `/root`, removed again.
- **Raspberry answered open item 1** (its CONTRACT §4, 2026-12-05): `rb_curl_rewrite_static_url` leaves `/notice/` and `/img/read/notice/` paths unchanged, with host tests; a rebuilt APK is in its PLAN, the IPA needs the Mac build. Not yet reviewed or acknowledged in CONTRACT §10.
- **qbe, second diff (owner: "the migration has been stable enough that we can start integrating"):** read-only, report `%TEMP%\opencode\cherry\qbe-diff-20261206\report.md`. MD5 of every file, against production and every archive entry, plus the uploader run with qbe as a 7th root.
  - **Production = the six-root plan byte for byte:** per-folder digests of the VPS bucket's MD5s match the local plan on all 30 folders (352,295 objects + 7 indexes).
  - **What the uploader would add:** 196,668 objects / 1,044 MB as it is (incl. all 132 qbe packs). Items: 22,806 new ids (21,815 renderable), 1,566 healed, renderable 43,543 → 66,924. 237 converted ids become originals. 90 of 239 known gaps closed.
  - **New findings vs the 2026-12-02 survey:**
    - `interior/123400191` is zero-filled in production: 22 robo files are all `0x00`. qbe has intact copies, but earlier roots win, so the uploader needs "zero-filled = partial" to heal it.
    - 21 pets are served with only artsitem + `dp.png`; qbe completes them (behavior, skeleton, texture).
    - 65 served ids could get an original `dp.png` from the iOS `cache/arts_item_*` thumbnails in qbe, robo and Quacky. The uploader does not read that layout.
    - 74 real item conflicts in 26 ids (the size-only survey saw 36): production keeps the later revision in all of them. 18 ids would mix revisions (16 only previews).
    - 126 of qbe's 197 packs are new: 65 garden packs are already served, and 5 world packs equal served packs under another stem.
    - Also new: 65 Lucky Spin themes, 35 dye tube sets, Circle background 27, butler voices 6 × 44 (need an `origSources` entry) and 4 season stamps.
  - **Blocker for an upload:** the lab's R2 credentials answer HTTP 401 (`cherry-assets verify`, 2026-12-06). The owner needs to supply a working key. The cost estimate stays inside the free tier.
  - **Next:** the owner's decisions (report "Decisions for the owner"), then a design proposal (pause first so the owner can raise effort).
- **Later, 2026-12-06: the owner's decisions.**
  1. qbe becomes the 7th root.
  2. Upload all its map packs, but none should join the first-run download. The server already lists only the packs that `gardens.json`, `squares.json` and `circle.json` reference.
  3. Approved the three uploader fixes.
  4. Asked for recommendations on features and on the Traditional Chinese table: tw text with the 10.1 English as fallback, the original `.ast` files untouched.
  - **Code (gate green, uncommitted at this line):**
    - `cmd/cherry-assets`: `qbeDataset` in `archiveRoots` with no pack limit.
    - `partialFile` also skips zero-filled files (`zeroFilled`).
    - `thumbObjects` fills a missing `dp.png` from iOS `cache/arts_item_<kind>_<id>/dp.png`.
    - qbe's `butler/butler_voice_master` and `season_master` added to `origSources`.
    - Tests: `TestZeroFilledFileIsPartial`, `TestThumbnailFillsMissingDp`, and new counts in `TestCacheOriginsFromTheArchive`.
  - **Local `convert` rerun:** the generated tree was backed up first to `%TEMP%\opencode\cherry\qbe-diff-20261206\generated-pre-qbe\`. Converted ids went 1,203 → 966.
  - **`plan`:** 547,278 objects / 3.57 GB. Compared with production:
    - −2,072 `cherry/item/` files (the 237 ids that are now originals).
    - +197,055 keys, including 83 thumbnails (qbe 65, robo 12, Quacky 6), 264 voices, 40 season files and 132 packs.
    - The 22 zero-filled `interior/123400191` keys now come from qbe.
    - No original key is removed.
  - **Not uploaded.** The lab R2 key answers 401, and the upload path is open: the owner asked how uploading works without R2. Proposed: export the delta plus the indexes to a folder, send it as one tar with the owner's `scp`, unpack on the host and check per-folder digests. Then remove the stale converted files and `.items.json` and restart on the owner's go.
  - **Proposals still to write (pause for effort first):** the export path, the tw string table merge (built by Cherry, served only on `/arts_tx_tw_<ver>/`), and which packs and features to use.
  - **Committed as `8c12bff`** (CI green). The owner allowed commits again on 2026-12-06.
- **Later, 2026-12-06: the owner's picks.**
  - **Upload path:** straight to the VPS, not through R2. `cherry-assets` exports the delta plus the indexes, the owner sends it with `scp`, and the main agent unpacks it and checks the digests. R2 is then no longer the master copy.
  - **Places (#2), all new designs turned on:**
    - 6 Squares: Frozen 2, Little Mermaid, Marvel, LINE PLAY 7th, the 8th-anniversary `square_8`, Pepper. One pack each; about +4.5 MB on the first-run download; plain Squares with no mini-games.
    - 5 Garden looks, each with a matching landscape item.
    - 11 Circle rooms, through a new room-choice feature.
    - The 96 older map revisions are uploaded but listed only when a season uses one.
  - **Features (#4), all of them:**
    - Voice Book for all 7 butlers; 20 Avatar Pic frames.
    - The tw table merge: tw text, with the 10.1 English as fallback where tw has no row or its placeholders differ.
    - The 30 complete Lucky Spin themes, rotated; 35 dye tubes; Circle background 27.
    - Circle room choice; 4 Treasure World season looks.
    - The 21 completed pets need only a device check.
  - **Next:** design proposals, one per piece, after the owner has had the chance to raise effort. The export path comes first, since every other piece needs the upload.
- **Later, 2026-12-06 14:11: the qbe assets are in production** (owner's go).
  - **How:** `cherry-assets export` was committed as `1b9a6ff`, and CI passed. The tar went over with Windows OpenSSH `scp` (Git Bash's ssh cannot read the key file). It was staged and checked, applied, and the server restarted (listening 14:12:09).
  - **Check:** all 547,285 files were checked by MD5 against the plan. First minutes: 0 5xx/429/panics and 0 item-file 404s (274 in the 6 minutes before).
  - **Rollback:** `/var/lib/cherry/backup-pre-qbe1-20261206/rollback.sh`. **Delete that folder around 2026-12-13** if nothing broke.
  - **Next export's base:** `%TEMP%\opencode\cherry\qbe-export-20261206\qbe-1.tar.plan.tsv`, which matches production as of now.
  - **R2** is stale; the owner decides later whether to delete it.
  - **Next:**
    - proposals for the tw table merge, the places (6 Squares, 5 Gardens, Circle room choice) and the features (Voice Book, frames, spins, dyes, background 27, Treasure World looks); pause for effort first;
    - a device check of the 21 repaired pets, when the owner wants one.

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
