# Production readiness tracker

Status: `[x]` implemented and verified · `[~]` partial · `[ ]` missing. Section numbers refer to the production-readiness brief (2026-11-15). Earlier milestone history lives in git and DECISIONS.md.

## Audit baseline (2026-11-15)

- Local: `go vet` clean, `go test -race ./...` pass (Mongo-backed tests skip without a test DB), web lint and build pass.
- CI (GitHub Actions, Docker): Go unit + MongoDB integration + Playwright E2E pass.
- Phase A runs no tests on the production Raspberry Pi. Docker-dependent suites run in CI.

### Already implemented (verified by tests)
Argon2id, session cookies, CSRF, login rate limit, per-user ownership, atomic quota reservation, chunk format v1 (64 MiB chunks, 1 MiB AES-256-GCM segments, per-file DEK, HKDF key hierarchy), Google Drive provider (drive.file), resumable uploads with SHA-256, verified downloads, HTTP Range with segment-aware reads, tombstones and GC, projected-fill placement with physical reservations, share links with download sessions, basic credential vault, audit log, encrypted recovery bundle and restore, MongoDB auth with least-privilege app user, password change/reset, CasaOS single-app packaging, en/tr UI.

### Defects found by the audit
1. **Reservation leak on crash:** `drives.reservedBytes` is released in-process only, so a crash during a chunk upload leaves space reserved forever.
2. **Orphan without trace:** if the process dies after the Drive upload but before the DB commit, the object is unreferenced and unrecorded.
3. **Auth misclassification:** every `oauth2.RetrieveError` (including 5xx and network errors at the token endpoint) marks the account AUTH_REQUIRED; only `invalid_grant` should.
4. **Same-name upload:** a name conflict is detected only at completion, after all chunks were uploaded.
5. **Restore and export:** restore is not retryable after a mid-way failure; export reads collections at different points in time.
6. **Account identity:** reconnect matches accounts by email only (no stable Google ID, no `login_hint`, no wrong-account rejection).

## Phase A — development

### §3 Initial registration (setup_token removed)
- [x] First user registers (username, email, password) and becomes Owner; atomic, race-safe → D-015
- [x] Registration closed after the first Owner; Owner controls later accounts
- [x] DB unavailable ≠ empty DB (fresh / existing / restored / unavailable)
- [x] Remove setup_token code, config, UI, docs, tests; docs/INITIAL_SETUP.md

### §5 Google account management and reauthorization
- [x] Separate auth state and storage state; derived status Healthy/Auth Required/Temporarily Unavailable/Rate Limited/Storage Full/Draining/Disabled (no separate "Refreshing": refreshes are synchronous and recorded as last refresh) → D-016
- [x] Display name, stable Google ID, last API success, last token refresh, capacity figures
- [x] Reconnect with `login_hint`, PKCE, identity verification, wrong-account rejection (grant revoked), no duplicates; docs/ACCOUNT_REAUTHORIZATION.md
- [x] Affected-files view per account; Owner notifications (live: reauth, unavailable, full, ≥90% capacity, pool blocked, storage job waiting; stored: upload blocked, GC failures, missing chunks, drain left chunks behind)

### §6 Credential vault
- [x] Optional, AES-GCM sealed with a key derived from the master key (outside MongoDB), Owner-only, reveal re-authenticates
- [x] Opt-in setting (existing users migrated on); fresh Owner password confirmation (5 min, per session) for save/reveal/delete and recovery export; copy; Google sign-in link (opens Google, never submits the password); sealed vault included in recovery bundles → D-018

### §7 Recovery snapshot and restore
- [x] Snapshot-consistent export (snapshot read concern), bundle v2 with per-collection SHA-256 and counts, migration list; vault and settings included — defect #5 → D-020
- [x] `restore --dry-run`; compatibility check (unknown migration → refuse); interrupted restore marked, app refuses to start, same bundle retries from scratch, other bundles refused
- [x] `pinakes backup` (stdout, passphrase from env) for cron; docs/BACKUP_AND_RECOVERY.md with scheduled backups and clean-install procedure
- [x] Clean-install DR drill on the Pi (throwaway stack, Phase B)

### §8 Crash recovery and reservations
- [x] Leaked chunk reservations released at startup (reservations live only for one chunk PUT; single instance) — defect #1 → D-019
- [x] Crash leftovers are found by listing the Drive folder, not by op records: reconciliation report (in use / queued / orphaned / foreign / missing) — defect #2 → D-019
- [x] Idempotent upload creation (Idempotency-Key; same session returned with received chunks); same-name refused at creation — defect #4

### §9 Drain, rebalance, orphans
- [x] Draining state, persistent restart-safe jobs (one active), copy (no decryption) → verify (Google MD5) → atomic switch → delete via GC; waits on no space / egress / auth / unfinished uploads; failures listed → D-021
- [x] Rebalance dry-run (per-account plan to the pool average, 5-point tolerance) and execution; capacity checks before a drain
- [x] Orphan detection, dry-run, 24 h grace period, only Pinakes chunk names, Owner-confirmed (fresh password) cleanup via the GC

### §10 Disaster-recovery tests
- [x] Total database loss → restore from bundle → byte-exact downloads; master key recovered; fresh-install key kept aside
- [x] Interrupted restore (fault injection) → startup refused → retry with the same bundle; other bundle refused; tampered and newer bundles refused
- [x] Export under concurrent uploads stays a consistent snapshot
- [x] Restore of an older bundle → reconciliation reports later uploads as orphans and deleted files as missing; missing chunks fail clearly
- [x] Crash leftovers (reservations, orphan objects), drain across a restart, missing chunks during a drain
- [ ] Same drills on the Pi with real Google accounts (Phase B/C)

### §11 Security
- [x] PKCE (S256) for Drive consent
- [x] CSP (same-origin only, no inline script/style, frame-ancestors none), COOP, Permissions-Policy
- [x] Session list (device, IP, created) with per-session and "everywhere else" sign-out; fresh-confirmation window per session (D-018)
- [x] Container hardening: app read-only rootfs + tmpfs /tmp, cap_drop ALL, no-new-privileges; mongo no-new-privileges; log rotation (CasaOS acceptance to verify in Phase B)
- [x] HTTPS via Tailscale Serve documented (docs/DEPLOYMENT.md); sign-ins and failed sign-ins audited

### §12 Drive reliability
- [x] `invalid_grant` vs transient errors; forced refresh before declaring AUTH_REQUIRED
- [x] Per-account and per-project quota-unit rate limits; jittered backoff with retry budget; circuit breaker; HTTP timeouts; metrics; daily egress cap → D-017

### §13 Owner unlimited logical quota
- [x] Owner unlimited (still bounded by physical capacity); migration for existing owners

### §14 Browser resume and E2E
- [x] Resume after refresh/restart: choosing the same file again continues the open session (key = folder, name, size, mtime); sessions kept after connection failures
- [x] Same-name policy: refused when the upload starts (409 name_taken), never overwritten
- [x] Pause / resume / cancel in the upload queue (pause keeps the server session; resume sends only missing chunks); E2E with throttled chunk requests
- [x] Playwright: first registration, upload/Range/share, connect, revoked grant, wrong account, reconnect, vault, notifications, consistency check, drain with byte-exact download

### §15 Deployment
- [x] Log rotation and hardening (see §11)
- [x] Memory limits (+ GOMEMLIMIT), pre-upgrade image tag and database dump (last 3), `make rollback`, settings validated at startup, CasaOS icon inlined as a data: URI (verify CasaOS renders it in Phase B)

### §16 Performance
- [x] Next whole chunk requested while the current one streams (hides time to first byte); Drive API metrics (§12)
- [x] Index review: compound `{manifest.chunks.driveId, _id}` for the drain scan (was a per-step sort of every file on the account), `garbage.driveId` for reconciliation; other queries checked against existing indexes

### §17 Documentation and release
- [x] README, ARCHITECTURE (English, current), SECURITY, DEPLOYMENT, BACKUP_AND_RECOVERY, GOOGLE_OAUTH_SETUP, ACCOUNT_REAUTHORIZATION, INITIAL_SETUP, TROUBLESHOOTING, PRODUCTION_CHECKLIST, CHANGELOG
- [x] Version 0.9.0 (VERSION file, embedded at build, `pinakes version`, Owner metrics); third-party licence review (THIRD_PARTY_NOTICES.md, OFL texts shipped)
- [x] Project licence: Apache-2.0 (LICENSE, NOTICE)

## Phase B — Raspberry Pi deployment (done 2026-11-21)
- [x] Inspected the broken install read-only: database empty (0 users, drives, files, vault). Root cause: MongoDB couldn't restart (`fs.protected_regular=2` blocked rewriting the previous keyfile); CasaOS had also rewritten the definition (`$$` lost → empty health-check credentials, `mongo:9.0`, secrets written into a 0644 file)
- [x] Fixes (0.9.1): keyfile removed before recreation; MongoDB entrypoint/health check baked into a `pinakes-mongo` image; self-contained definition (init container generates passwords into the secrets directory, `*_FILE`); images published to GHCR by CI; `SKIP_DUMP`
- [x] Fresh install per the user's instruction (no backup; leaked passwords rotated; old key and empty database removed); first-run state left for the real Owner (Phase C)
- [x] Verified on the Pi: health, version, CSP, read-only root, no capabilities, no-new-privileges, log rotation, app without the root password; CasaOS sees one app with the inline icon; CasaOS Stop/Start/Restart and a reboot-like restart keep the master key and data; CasaOS Update leaves the app untouched
- [x] Full Playwright suite against a throwaway stack on the Pi (6/6); clean-install DR drill on a throwaway stack (backup → wipe → dry run → restore → old password → file listed); `make rollback`
- [ ] Not exercised: the pre-upgrade database dump (skipped as instructed); memory limits (the Pi kernel's memory cgroup is off — documented); visual check of the icon in the CasaOS UI (needs a CasaOS login)
## Phase C — Owner account and Google configuration (not started)
- ⚠ The Drive scope is `drive.file`: an OAuth client only sees files its own Cloud project created. Accounts connected through the current project keep needing that project. Switching the Pi to a new project owned by pinakes.auth makes their existing chunks unreadable unless the data is moved off first (drain) or those accounts keep the old client. Decide before switching; the reconciliation report shows such chunks as missing.
