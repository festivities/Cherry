# Cherry — Plan (PLAN.md)

Handoff, feature status and roadmap. Rules, lab facts and architecture: [AGENTS.md](AGENTS.md). Per-feature protocol reference, client limits and MENU build notes: [REFERENCE.md](REFERENCE.md) (split out of this file on 2026-11-10; in the Status and Roadmap rows below, `reference "Home menu"`, `"Economy" below`, "AGENTS limits", `AGENTS "Circle"` and similar section names now mean REFERENCE.md). Device testing notes: [TESTING.md](TESTING.md). Dated evidence and old snapshots: [HISTORY.md](HISTORY.md).

Last revision: 2026-11-30 ~16:00 (Claude Code, main agent; full staleness revision of the `.agents` files at the owner's request — superseded production and lab snapshots, done roadmap items, the feature verification table, lab-era testing notes and the long revision log moved verbatim to HISTORY "Docs revision 2026-11-30"; JICAMA and the append-only CONTRACT §10 untouched).

## Handoff protocol (user instruction 2026-10-05)

When the user says they are **moving to another conversation whose agent has no context at all**, the outgoing agent MUST record it here as **HANDOFF INITIATED** with a self-sufficient state snapshot, and the receiving agent MUST append **HANDOFF ACCEPTED** (dated, with any state corrections) once it has loaded context. Older INITIATED/ACCEPTED pairs move to HISTORY.md once accepted.

Earlier handoffs are in [HISTORY.md](HISTORY.md); the latest covers 2026-11-30 ~14:20 → ~14:30 (the seven player bugs of `3cf3ff6`), in the section "Docs revision 2026-11-30".

### HANDOFF INITIATED — 2026-11-30 ~16:00 host time (Claude Code, main agent → next session without context)

**State.** `main` is at the docs commit after `653820b` (pushed). Production runs **`3cf3ff6`** (deployed 2026-11-30 15:35 on the owner's go; `cherry.prev` = `3efecef`; schema v13; it includes `3e73822`). The owner raised the unit's memory limits to `MemoryHigh=10G` / `MemoryMax=12G`, persistent in the unit file (AGENTS Production, Shape). The host notes `/home/cherry/AGENTS.md` record both. **Public sign-ups are open** — never deploy, restart or touch `cherry.db` without the owner's explicit go for that batch.

**What happened this session (2026-11-30 afternoon):**
1. Seven player bugs from the owner, fixed or classified in `3cf3ff6` (REFERENCE section in brackets): What's NEW Square invite landing in another room → seat hold on the `cr36` accept [Square "Invite seat hold"]; sharing another player's Diary → the whole scrap feature built from the client [Friends "Diary share"]; "Invite to Circle" on members and on one's own profile → profile `circleId` keys [Friends "Profile Circle keys"]; furniture invisible when rotated → mirrored facings, Cherry-made `mr1_` [My Room "Rotation sprites"]; several Hearts through What's NEW → one Heart button per sender [News]; "Square map file not found" → re-measured, client-side [limits].
2. CONTRACT §10 entry of 2026-11-30 (`653820b`): Raspberry is asked to raise the client's hard-coded 5 s map-load timeout (`FMOV S1, #5.0` at `0x18d7814` in `NaLogicWorldMap::Update` → `#30.0`) and, optionally, to drop a pack that cannot load. The owner relays it.
3. Deployed `3cf3ff6`; memory limits raised; the `.agents` files revised for staleness (moved material in HISTORY "Docs revision 2026-11-30").

**First action for the next session:** read AGENTS and this block; check production read-only (main agent only, `oracle-ubuntu-ssh`; read `/home/cherry/AGENTS.md` first): `cat /home/cherry/bin/cherry.commit` (`3cf3ff6`), `curl -s 127.0.0.1:8099/healthz`, `systemctl is-active cherry cherry-backup.timer`, `systemctl show cherry -p NRestarts -p MemoryCurrent -p MemoryHigh -p MemoryMax`, filtered journal counts; verify `.opencode/line-play-artifacts` (ten entries, git-ignored at `.gitignore:35`); read Raspberry's CONTRACT "Requests to Cherry" for an answer on the timeout; append HANDOFF ACCEPTED below.

**Open backlog (ask the owner what comes first):**
1. Device checks on AVD Raspberry (the owner's aid 10 — ask first): Diary share (share, inner-card tap, share list, News card, denied card after the original is erased), mirrored furniture facings in Room Deco (alignment), the profile Circle card (a member, one's own profile, the Square mini profile), one News Heart button, a Square invite into a nearly full room.
2. Journal watch after the deploy: `cherry: diary scrap` / `diary scrap refused`, `SQUARE room N full … placed in room` (should no longer follow an `invite accept`), item 404s on `fr_/fl_/br_/bl_` files (should drop where a mirror partner exists).
3. Raspberry follow-ups (owner relays): the whisper `EndWhisperChat` recursion patch (REFERENCE limits) and the map-load timeout (CONTRACT §10, 2026-11-30).
4. Garden follow-ups from 2026-11-29: refund the 99 buyers of the 10 hidden incomplete decor items?; wire `POST /v4/inven/recycle/garden` (harmless 404s today).
5. Carried: device check of the 12 lake fish spots; LINE Stadium soccer super shots (unaudited); goalkeeper NPC (deferred: no outfit ground truth); seasonal winter Squares device check; Circle crash re-measure after `1ab9bc2`; volunteer `/items` name promotion; R2 Class B / OCI outbound watch.
6. If the mirrored facings misalign on a device (the client may anchor facings differently), adjust or drop the `thumbs.ServeMirroredFacing` call in `web/http.go` `handleRoot`.

**User instructions and decisions in force:**
- Deploy only on an explicit owner go per batch; commits of verified work may be made and pushed without asking (memory `autonomous-commits`).
- The owner's game memory outranks research. Reviews and Oracle host work are main-agent-only; when the owner asks for a main-agent-only session, use no subagents at all.
- Memory limits are the owner's (`MemoryHigh` stays above `GOMEMLIMIT`). Everything earlier stays (HISTORY handoffs): restart banner on every restart, never SIGKILL, banner ≤ 34 characters, optional staff reasons, hearts 30/day + quest at 20 + 24 h per-target cooldown, `egress.json` ON, never print banned words, Cloudflare costs first, never write private host values (domains, ports, addresses, Discord ids, player IPs) into tracked files, goalkeeper deferred, `squares.json` v1 live.

**Practical notes:**
- Verify protobuf wire types against `MergePartialFromCodedStream` and JSON reply shapes against the native parser in IDA (per-job copy of the pristine `.i64`; close without saving; delete the copy).
- Host ops: `privileged-command` is single-line only; **every journal or deploy-log read filters `grep -v " REQ "`, `grep -v "remote="` and `grep -v "TLS handshake"`** (those lines carry player addresses). A script that needs addresses internally goes to `/home/ubuntu` by `sftp-upload`, prints nothing identifying and is deleted afterwards.
- `cherry-deploy` may report "healthz not answering" (exit 4) because its probe runs before the ~20 s startup ends: recheck after 20 s before considering `--rollback`.
- Gate before any commit, push or deploy: `gofmt -l cmd internal data`, `go vet ./...`, `GOOS=linux GOARCH=arm64 CGO_ENABLED=0` `go build ./...` + `go vet ./...`, `go test -race -count=1 -timeout 550s ./...`, `CHERRY_TEST_NO_ARCHIVE=1 go test -count=1 -timeout 550s ./...`.

## Status (revised 2026-11-30)

Milestones M0–M4 (boot configuration, guest login, avatar creation, Garden, Closet) were runtime-confirmed between 2026-09-21 and 2026-09-30. Every feature described in REFERENCE.md "Feature reference" is built and live in production unless its section says otherwise (device-unproven parts are marked there); open device checks and open work are in the handoff block above and in Roadmap 6–7 below. The per-feature verification table (2026-10-05 → 2026-11-28: each feature with its device runs and commits) moved verbatim to HISTORY "Docs revision 2026-11-30".

## Roadmap

Done and moved verbatim to HISTORY "Docs revision 2026-11-30": 1 code restructure, 2–4 Economy Phases C–E, 4a operator data, 5 distribution (superseded by 8: the Raspberry-patched client), and 8 the platform refactor (all slices live since the OCI deploy of 2026-11-15 and the public opening of 2026-11-21). The decisions from them that still bind live in AGENTS (Policies, Workflow, Production, Code map) and REFERENCE. Still open from 8: player media files are not replicated by the backup (an operator switch, default off, not built); the gateway/session ports stay 10000/10123.

6. **Deferred / open:** (2026-11-11: the Gacha Shop pages, the POSTBOX badge, Style Magazine, Friend-profile CHAT, Garden idx42 and the face serial below were built or classified — "Status", last rows; 2026-11-12: the ride pet body and the Pet Book Ride cards are fixed (`7795db2`) and Friend-profile CHAT has its list, badge and banner (`7d1d06a`); still open from this list: styling slots (deferred by the user), the gacha odds page, video uploads, butler Book Chat / intimacy / skin shop (deferred), the watch-only chat limits in the handoff block) ~~gacha shop thumbnails, categories and "Most Liked" list~~ (done 2026-11-10); gacha odds page (→ Roadmap 8 P5: a publicly trusted cert on the operator's hostname; unreachable today: WebView rejects the self-signed cert; a device-side certificate install scoped to Cherry's hostnames — Cherry's current cert has `IsCA: true`, so it would need a non-CA leaf first — was discussed and not approved); ride pet 326400259 body (sub-armature displays); styling slots (zero-slot fixture today); Friend-profile CHAT (hangs) and Style Magazine (404s; the GIFT wish list is served since 2026-10-28); ~~guestbook replies, Diary comments/likes~~ (done 2026-11-08, `6806468`), video uploads; ~~friends-only Diary visibility~~ (client-inherent, AGENTS limits); POSTBOX home badge; Garden idx42 `ch_garden_enter_validate_req`; face-instance serial consistency on save (equipped faces report `invenSeq:"0"`); ~~LINE OAuth~~ (replaced by Discord sign-in, Roadmap 8 P6), minigames beyond Phase D, Windows client port; butler Book Chat, intimacy and skin shop (deferred by the user 2026-11-07); Pet Book Ride tab: three cards draw partial figures (stick-horse head, bunny ears + legs, ribbon + lollipop; 2026-11-08 `%TEMP%\opencode\cherry\miawpets-20261108\s27b-book-ride-scroll1-wait.png`) — likely props drawn without a rider; map the cards to ids before treating it as a gap.

7. **Not-yet-built MENU features (removed from the MENU 2026-10-28 until built; re-add the link type to `homeLinks` + a `data/menu.json` label when done; specs under `%TEMP%\opencode\cherry\menu-audit-20261028\`):** **complete 2026-11-03.** Butler (original roster b1–b7), Colorant (Dye Shop, Inventory, Base Shop, Bleach), Lucky and Jackpot Spin, Lounge Chat, Circle and Treasure World are built and device-verified; Story Gacha is hidden by user decision (no original stories exist). The build notes, user decisions and spec corrections per feature are in [REFERENCE.md](REFERENCE.md) "MENU features: build notes" (moved 2026-11-10); the state per feature is in "Status" above.

## Feature reference

Moved to [REFERENCE.md](REFERENCE.md) "Feature reference (current)" on 2026-11-10.
