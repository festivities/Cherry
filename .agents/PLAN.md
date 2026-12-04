# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-12-04 ~23:30 (Claude Code, main agent; HANDOFF ACCEPTED and the move to the VPS done: production on `24839da` there since 23:11, files served from a local bucket, Oracle frozen. Before that 2026-12-03 ~01:40: HANDOFF INITIATED; earlier handoffs in HISTORY)

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest pair covers 2026-12-02 ~17:10 → 2026-12-03 ~01:40 (section "From PLAN.md — handoff pair 2026-12-02 ~17:10 → 2026-12-03 ~01:40"), the one before 2026-12-02 ~02:20 → 2026-12-02 ~17:10.

### HANDOFF INITIATED — 2026-12-03 ~01:40 host time (Claude Code, main agent → next session without context)

**State.**
- **Repo:** `main` is at this docs commit. Code commits this session, all gate-green, CI green on `79c64b4`:
  - `54f56b8`: `cherry-assets upload` lists the bucket once (size + ETag) instead of one HEAD per object; `-concurrency` defaults to 64.
  - `af4a10c`: `TestSuggestedSyncReplyIsArray` follows the real clock. It was a time bomb from `e9d9fd2` that failed every run after 2026-12-02 11:00 UTC.
  - `79c64b4`: optional `r2_region` in `cloudflare.json` for S3-compatible stores other than R2.
- **Working tree:** 14 files under `internal/{admin,economy,lpn,store,thumbs}` show ` M` in `git status` but have no content diff. Their working copies were converted CRLF→LF so that `gofmt -l` passes; `core.autocrlf=true` writes CRLF on checkout. Ignore them and stage named paths only.
- **Archive:** `.opencode/line-play-artifacts` has 11 entries, git-ignored.
- **Production:** unchanged. It runs **`2d895d2`** since 2026-12-02 02:15, schema v14, R2 with `egress.json` ON, and the Google Trust Services certificate (renews by itself, chain to GlobalSign Root CA, ceiling 2028-01-28). Nothing was deployed or restarted this session. **Public sign-ups open:** never deploy, restart or touch `cherry.db` without the owner's go.
- **Code rollback:** `cherry-deploy --rollback` (via `systemd-run`) returns to `bde8ba2`.
- **Logs:** `/var/log/cherry/cherry-YYYYMMDD-HH.log`.
- **Aggregate production numbers,** read on 2026-12-02 at 21:25 for VPS sizing (no player identities), covering the 19.2 h since the 02:15 restart:
  - **Requests:** 88.1M, about 1,280/s on average: 41M API and 46.7M static. Of the static, 42.9M were redirected to R2: items 36.8M, bulk 6.0M, packs 96k.
  - **CPU:** 1.03 cores on average. The cgroup was throttled in 3.8% of periods (`CPUQuota=200%`).
  - **Memory:** RSS 2.3 GB (Go heap 1.1 GB); MemoryPeak 4.87 GB including page cache.
  - **Connections at 21:25:** ~920 session, ~930 gateway and ~4,370 HTTPS.
  - **Host network (all services):** 150–180 GB/day of transmit since Dec 1 (250–285 GB/day before the JSON gzip of Nov 30); the 10-minute peak is ~27 Mbit/s.
  - **R2-served traffic:** about 540 GB/day, estimated as redirects × mean object size per kind (±50%), so ~21 TB/month all-in if one box served everything.
  - **Disk:** state 5.8 GB (`cherry.db` 2.4 GB, media 1.6 GB, `backup-pre-09995ac-20261130` 1.8 GB), cache 3.8 GB, logs 2.3 GB.
  - **Accounts:** 8,288 (4,677 on 11-27; ~720 new a day).
  - **R2 Class B:** projected above 50M a month (owner), about $14/month. The cause is players' misses on the R2 custom domain; the owner's Cache Everything rule is already in place.

**What this session did (2026-12-02 ~18:00 → 2026-12-03 ~01:40; main agent):**
1. **Raspberry:** its bundled-roots reply (`fbfe73f`) was reviewed in code and acknowledged in CONTRACT §10 (2026-12-02 ~18:10).
2. **qbe donation** (`qbe-backup-20261202`, iOS v8.1.0.1, `tw`, cache 2019-04 to 2021-03): surveyed read-only, report `%TEMP%\opencode\cherry\qbe-survey-20261202\report.md`. **Deferred by the owner on 2026-12-03:** it is not an uploader root and nothing was uploaded. Highlights:
   - 22,806 new item ids (21,815 renderable) and 1,566 healed ids.
   - New designs: 11 Circle rooms, 6 Squares and 5 Gardens.
   - Butler voices for all 7 butlers.
   - A **ground-truth Traditional Chinese `arts_strings.ast`**: 5,991 of 10.1's 6,575 rows, 5,617 of them translated.
3. **Uploader** sped up (`54f56b8`) and **`r2_region`** added (`79c64b4`).
4. **Backblaze B2 behind Cloudflare: evaluated and then abandoned (owner, 2026-12-03).**
   - B2's API calls and its egress to Cloudflare are free.
   - But the new B2 account was throttled at ~50 uploads/s (S3 `503 SlowDown`) and ~20 public downloads/s (`429`), below R2's ~22 misses/s, despite the documented default of 500/s.
   - The owner's B2 bucket `cherry-assets` (`us-west-004`) and two keys still exist. The key files are `%TEMP%\opencode\cherry\qbe-survey-20261202\cherry-uploader.txt` and `cherry-server.txt`: the owner should revoke the keys and delete the files. Never print them.
   - Benchmark results and source: `%TEMP%\opencode\cherry\b2bench-20261202\`. DATASET.md §5 records the finding.
5. **Hosting move decided.** The owner is buying a VPS to move Cherry off the shared Oracle host and to **serve everything from the VPS instead of R2**. **Location: Europe (owner, 2026-12-03; replaces the Chicago offer; provider not recorded).** Sizing target from the Chicago offer: 8 vCPU, 16 GB RAM, 300 GB SSD, 60 TB/month at 1 Gbps, 1 IPv4 (IPv6 available).
   - Advice given: Ubuntu 24.04 LTS (Debian 13 runner-up); a neutral hostname, never the staff hostname (the provider may publish it as PTR); check `systemd-detect-virt` = `kvm`.
   - Earlier candidates were rejected for being in the UK (a 4-core offer) or for lacking an Asian location within budget.
6. **Client download behaviour settled** (static, main-agent-verified in IDA): `%TEMP%\opencode\cherry\download-conc-20261203\download-concurrency-spec.md`.
   - File downloads (patcher lists, packs, item art, pictures) run on an 8-thread pool with an in-flight limit of 8 (`ADIManager` ctor `this+216 = 8`).
   - There are 8 curl handles created once; `CurlWrapper::Reset` is `curl_easy_reset`, so connections are reused.
   - The first-run patcher queues every file at once (`StartFileDownLoadStep`).
   - API calls mostly run one at a time on a 1-thread command pool (`ADICMDThread`).
   - Cherry's game HTTPS `IdleTimeout` is 30 s.
   - The server snapshot agrees: most client addresses hold 7–13 open HTTPS connections.

**Next: the VPS migration — DONE 2026-12-04 (see HANDOFF ACCEPTED below); the plan as written then:**
1. **Design point:** Cherry reads every original through `assets.Archive`, a local read-through cache (`/var/cache/cherry/static`) backed by the S3 store named in `cloudflare.json`. Without that file, originals are 404/placeholders. "Serve everything from the VPS" therefore means one of three options. **Option A is recommended; the owner has not chosen yet.**
   - **(A)** Keep R2 as the backing store, warm or prefill the VPS cache once (~352k reads, one time, well under the free 10M), and set `egress.json` OFF so Cherry serves files itself. R2 Class B then falls to the VPS's own cache misses, near 0.
   - **(B)** The same, plus Cloudflare in front of the files: `egress.json` points at a Cloudflare-proxied hostname whose origin is the VPS on port 443. That needs a small new route serving bucket keys from the local copy.
   - **(C)** No S3 at all. This needs a code change so that a local dataset directory is the archive source, which is an owner decision (AGENTS Policies: no runtime archive reads; DATASET.md).
2. **Latency.** Europe is about 160–250 ms round trip for Asian players [I: typical Frankfurt–Singapore ~160 ms, –Bangkok ~190 ms, –Taipei/Tokyo ~230–250 ms]. Estimates from the spec above:
   - Without a CDN: first install +~5 min (12,900 files / 8 parallel × RTT), a shop page ~2.5 s instead of ~0.4 s, and each API call +~0.2 s, the same as EU/US players have today.
   - Option B removes most of the file penalty.
   - Old iOS builds without SNI stop looping once Cherry serves files itself (options A and C).
3. **Keep the same public hostname and the same ports.** Patched APK/IPA clients carry the endpoint host and port map baked in, and the Discord redirect URIs include the port. Only the DNS A record changes, so lower its TTL a day ahead. The values are in `/home/cherry/AGENTS.md` on the Oracle host and in `%LOCALAPPDATA%\Cherry\deploy\oci.md`; never write them into tracked files.
4. **Build the box:**
   - Updates, SSH hardening, a system user `cherry`, the pinned Go and the build script (copy `/home/cherry/bin/cherry-build` and `/usr/local/sbin/cherry-deploy`), sysstat, and `log.dir`.
   - The unit, with `GOMAXPROCS=8`, `GOMEMLIMIT` about 6–8 GiB and `MemoryHigh` above it (the 2026-11-28 freeze lesson); keep the restart banner and never SIGKILL.
   - Firewall: the same game ports plus the staff port.
   - certbot with Google Trust Services (EAB from the owner's GCP project `cherry-cert`, `preferred_chain = GlobalSign Root CA`, DNS-01 via the Cloudflare token) and the deploy hook.
   - The daily `cherry-backup` timer to the private R2 backup bucket.
5. **Seed:** copy `/var/cache/cherry` from Oracle (rsync over SSH, ~3.8 GB) or warm it from R2.
6. **Cutover,** a short announced outage:
   1. Restart banner, then stop Cherry on Oracle.
   2. Copy `cherry.db` with its `-wal`/`-shm` (stopped), `profile-media`, `room-media`, `diary-media`, `config/`, `generated/`, `cherry.json`, the session secret (**losing it logs every player out**), the Discord secret, `cloudflare.json` and `egress.json` set per option A or B, and `allowlist.txt`.
   3. Repoint DNS, start Cherry, check healthz, sign-in, a Garden entry, the logs and the staff UI.
   4. Keep Oracle's data untouched for a week as the rollback.
7. **After the move, watch:**
   - CPU at the evening peak (`sar -u`): plan more capacity above a sustained 70%; above 5% steal, the provider is overloaded.
   - Transfer against the 60 TB/month cap.
   - `frames_dropped`, `save_ns_max`, and Network Error reports.
   - Offered to the owner: a CPU/steal card next to the outbound-bandwidth card on the staff dashboard.

**First checks for the next session (read-only):** the carried checks below. Also ask the owner whether the VPS is bought, which option (A/B/C) they choose, and whether the B2 keys are revoked.

**Open backlog (ask the owner what comes next):**
1. **VPS migration** (above).
2. **qbe integration: deferred.** When resumed, follow the report's "Integration" column. Items, frames, spins, dyes and the tw string table each need decisions; the tw table needs a per-language tx list and a call on its 584 missing rows (original as is, or a Cherry-made merge with English).
3. **First-run download and bandwidth levers** (measured 2026-12-03, not built; data `%TEMP%\opencode\cherry\firstrun-20261203\`; AGENTS "Policies" has the totals). Each MB saved is saved ~600×/day. From Europe the wait is driven by the file count (9,874 of 12,855 files are under 16 KiB; 8 at a time; ~0.2 s per Asia round trip), not by the MB. Measured byte cuts: gzip the `.plist .aniproj .xml .json .ast` files (−61 MB; the client asks for gzip on exactly these [S], `egress-20261123\client-http-spec.md` §5; one device check of the file-download path); drop the 137 unreferenced map packs from the list (−12.8 MB; they stay in R2); junk records `*.r47909`, `*.r48015`, `desktop.ini`, `checker.ini`, the subui copy of `MarbleChallengePopup.plist` (−0.8 MB). Wait-time levers: static files straight from a CDN edge (no Europe hop; a CONTRACT change), more parallel client downloads (Raspberry), BBR and `tcp_slow_start_after_idle=0` on the VPS. Owner decisions pending; a proposal comes next. Also: lower the 16 KiB JSON gzip threshold after a log look at the heaviest routes.
4. **Raspberry follow-ups** (CONTRACT §10): answered on its side and waiting on APK distribution: bundled roots `fbfe73f`, `[AA-004]`, the Square map-load timeout, the Custom Tabs picker, picture-upload marks. Check Raspberry's CONTRACT §4 for the whisper `EndWhisperChat` patch and the iOS `egress.json` 302 loop.
5. **Carried from the previous handoff (HISTORY, pair 2026-12-02 ~17:10 → 2026-12-03 ~01:40):**
   - The Android 7.0 sign-in confirmation and the certificate renewal check.
   - Preview-404 and room-save-refusal counts.
   - Badge 1980000000 replacement and how players earn badges.
   - Owner decisions: Suggested order / `mutual_text`, red official name in Squares, Pet hearts.
   - Device checks (only on owner go): Interior Shop previews, Garden NPC placements, new fish spots, My Room save edge cases.
   - Guestbook freeze, Garden follow-ups, LINE Stadium super shots, the goalkeeper NPC, the official brand home, seasonal Squares, the Circle crash re-measure, volunteer `/items` names, disk on Oracle (~77%).
   - Re-check the certificate plan before 2028-01-28.

**User instructions and decisions in force:**
- Deploy and host changes only on an explicit owner go per batch. Verified work may be committed and pushed without asking (memory `autonomous-commits`). Reviews and Oracle host work are main-agent-only. Pause before a design proposal or implementation so the owner can raise effort.
- Reading production player data (even counts) needs the owner's explicit authorization. Aggregate traffic and resource metrics were read on 2026-12-02 at the owner's request for VPS sizing.
- Device tests on AVD Raspberry (aid 10) end the owner's iPhone session: ask first.
- Logging stays complete (owner, 2026-11-30).
- **2026-12-03:** B2 abandoned; R2 stays until the VPS move. qbe deferred. VPS in Europe (the Chicago offer is dropped). The owner prefers serving everything from the VPS; option A/B/C is still open.
- **2026-12-02 and earlier:** GTS certificate plus Raspberry's bundled roots; keep the "Return to LINE PLAY" handoff page and the Custom Tabs preference; permit rooted Android (`[AA-004]`); stock Room Party tiers; and everything in the HISTORY handoffs (Garden fishing on 195 spots, official.json booleans default `true`, moderators draft / the owner reviews, client-render picture gate, owner-uploaded badge pictures, memory limits, restart banner, banner ≤ 34 chars, hearts rules, `egress.json` ON, never print banned words, never write private host values into tracked files).

**Practical notes:**
- **IDA:** copy the pristine `%TEMP%\opencode\cherry\libgame.so.i64` to a uniquely named file under `lib\arm64-v8a\`, open only that, close without saving and delete it. The pristine file was unchanged at 896,663,562 B on 2026-12-03.
- **Host ops:** read `/home/cherry/AGENTS.md` first (`privileged-command`, single line only). Deploy only via `systemd-run --unit=cherry-deploy-<c>`; recheck healthz after ~20 s. Append a log line to the host notes after every host change.
- **Gate:** `gofmt -l cmd internal data`; `go vet ./...`; the Linux arm64 build and vet; `go test -race -count=1 -timeout 550s ./...`; `CHERRY_TEST_NO_ARCHIVE=1 go test -count=1 -timeout 550s ./...`.
- **Bash heredocs on this PC mangle `\n` and `\b` inside Python snippets** (twice this session): write scripts with the file tool.

### HANDOFF ACCEPTED — 2026-12-04 ~22:00 host time (Claude Code, main agent; this session did everything itself at the owner's request, no subagents)

**State corrections:** the VPS is in Europe (provider, place, address and names only in the private notes): 8 vCPU, 16 GB RAM, a **100 GB disk** (the plan said 140 GB; the owner may ask the provider), 40 TB/month at 1 Gbps, one backup slot, Ubuntu **26.04.1** LTS (not 24.04), amd64. Reached with its own SSH MCP tools as `root` (key only; tool names in the private notes). The owner chose (2026-12-04): **no R2 for game files** (option C: a local folder), keep **both R2 buckets idle** (the asset bucket as a cold copy, the backup bucket keeps the daily DB backup), **Cloudflare CDN later** once stable, and the owner removes every trace of Cherry from the Oracle host after confirming the data is intact and players report no problems.

**What this session did (2026-12-04 ~21:30 → ~23:30):**
1. **`24839da`** `assets: local_dir bucket`: `cloudflare.json` `{"local_dir": "/abs"}` makes the bucket a local folder (read-only client: Get/Head/ListPage from disk, Put/Delete refused; the store serves files in place, `ItemDir` points at the bucket folder). Gate green twice, CI green. DATASET.md §4 (old §4 → §5, §5 → §6).
2. **New host built:** user `cherry` and the Oracle layout (`/home/cherry`, `/var/lib/cherry`, `/var/cache/cherry`, `/var/log/cherry`), clock `Etc/GMT-8`, ufw (22 + the five Cherry ports), BBR/fq + no slow start after idle, pinned Go 1.27.1 amd64, `cherry-build`/`cherry-deploy`/`cherry-backup`/`cherry-cert-deploy`, units (no CPU cap, `GOMEMLIMIT=9GiB`, `MemoryHigh=12G`, `MemoryMax=13G`, `TasksMax=4096`, `LimitNOFILE=262144`), the whole certbot tree (GTS account, lineage `cherry`, Cloudflare token). Host notes `/home/cherry/AGENTS.md` (the Oracle notes kept as `AGENTS-oracle.md`).
3. **Data path:** Oracle pushed to a temporary restricted user `cherry-migrate` (key `/home/cherry/.ssh/migrate` on the Oracle host; both public keys were redacted in tool output, so the key went host to host over a one-minute listener open only to the Oracle address, and both sides compared hashes). The R2 bucket was mirrored into `/var/lib/cherry/bucket` (352,302 objects, 2.4 GB; per-prefix parallel rclone because one 352k-key listing ran at ~100 keys/s; `dress` fetched by key list from the Oracle originals index; `rclone check` both ways clean on all 25 prefixes).
4. **Rehearsal** on a consistent snapshot (full `integrity_check` ok, schema 14), loopback only: checkresource2 (adr + ios) and the five update lists byte-identical to production's; 200/200 sampled list entries/packs and 180/180 item files served correctly. A first try failed closed (`CUSH003E1 has no art`) because of a permissions race of the copy, which shows the startup checks catch an incomplete bucket.
5. **Cutover 23:09:32 → 23:11:58 (down 2 min 26 s):** banner to 755 sessions, clean stop, Oracle unit disabled plus a start-skipping drop-in, Oracle backup timer off; final push 82 s; SHA-256 of `cherry.db` matched before and after the install, `quick_check` ok; the owner repointed both A records. First minutes on the VPS: 0 5xx/429/frame limits/panics/conn refusals, `checkSession` 109×200 1×404, no forced re-sign-ins, every file served locally.
6. CONTRACT §10: request to Raspberry for more parallel file downloads (owner's go).

**Open after the move:**
1. **Owner:** Owner Settings → Server limits → "Connections in total" 12,000 → about 40,000 (live; the unit allows it). With redirects off every download connection now lands on Cherry.
2. **DONE 2026-12-05 (owner confirmed; a fresh VPS backup in R2 first):** decommission the Oracle host (main agent, with the owner's go): units + drop-in, `/usr/local/sbin/cherry-*`, user `cherry` and its home (incl. `/home/cherry/.ssh/migrate` and `/home/cherry/migrate/`), `/var/lib/cherry`, `/var/cache/cherry`, `/var/log/cherry`, the firewall line `cherry` (rules.v4 + live), the certbot lineage `cherry` and its renewal/hook; the owner removes the OCI ingress rules. On the VPS then remove the `cherry-migrate` user. Cloudflare afterwards (owner, guided): TTL back to Auto; the R2 custom domain and its cache rule are no longer used by players (keep or remove; removing it stops any public read of the cold copy).
3. **Staff dashboard bandwidth card** projects against Oracle's 10 TB/month (`internal/admin/bandwidth.go` constant; a label only, nothing is capped): make it a config key, 40 TB on the VPS, with the next deploy (owner asked about it 2026-12-04).
4. **Watch** on the VPS: evening peak CPU (`sar -u`; sysstat installed), steal, transfer against 40 TB/month, `frames_dropped`, `save_ns_max`, Network Error reports from players. Then the CDN step (owner: later).
5. **DONE 2026-12-05 ~01:20 — backups to Backblaze B2 (owner, revised twice the same day: weekly, kept 3 months; first run 910 MiB snapshot + 35k pictures in 17.6 min, verified):** one database snapshot a week (prefix `weekly/`, hidden after 90 days and deleted a day later, so the last ~13 are kept) plus the pictures (incremental mirror under `media/`, deleted pictures kept 90 days), pruned by B2 lifecycle rules; R2 then stops receiving backups and its copies age out (14-day rule). Estimate at $6.95/TB-month after 10 GB free (B2 page, read 2026-12-05): $0 in December, about $0.10-0.30/month from January to March, about $0.75/month after a year (worst case about twice that). Trade-off told to the owner: a disk loss can cost up to a week of progress. The R2 backup is retired (key removed from the VPS; the owner deletes its bucket and token). B2 API calls (classes A–C) are free; class D (notifications) is unused.
6. The backlog of the 2026-12-03 handoff (qbe deferred, first-run levers, Raspberry follow-ups, carried items) stands.

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
