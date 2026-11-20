# Changelog

Pinakes follows [semantic versioning](https://semver.org). Until 1.0.0, minor releases may change behaviour; each entry lists the **database migrations** it applies, because rolling back across a migration needs the pre-upgrade database dump ([docs/DEPLOYMENT.md](docs/DEPLOYMENT.md#rollback)).

## 0.9.0 — 2026-11-20

Production-readiness release. Upgrading keeps all users, files, Drive accounts, tokens, settings and the master key.

**Migrations:** `2026-11-15-drive-state-split`, `2026-11-15-owner-unlimited-quota`, `2026-11-17-vault-opt-in` (all additive and idempotent).

### Setup and accounts
- No setup token: on an empty database the first registered account becomes the Owner, atomically. An unreachable database is never mistaken for an empty one.
- Registration asks for username, email and password; sign-in accepts either username or email.
- The Owner has no logical quota (existing Owners are migrated). Physical Drive capacity still applies.
- Sessions record device and address; **Settings → Signed-in devices** can sign out one or all other sessions.
- Sensitive actions (credential vault, recovery export, orphan deletion) need the password again, valid for 5 minutes in that session.

### Google Drive accounts
- Accounts are identified by Google's stable account ID. Auth state (`OK`, `AUTH_REQUIRED`) and storage state (`ACTIVE`, `FULL`, `DRAINING`, `DISABLED`) are separate; the UI shows Healthy, Sign-in required, Temporarily unavailable, Rate limited, Storage full, Draining or Disabled.
- *Sign-in required* is only set after Google rejects a forced token refresh; outages and timeouts never trigger it.
- Guided reconnect with PKCE and the account preselected; signing in with the wrong account is refused and that grant revoked; no duplicates.
- Every Drive call is rate limited in Google quota units (half of Google's per-minute limits, per account and per project), with jittered backoff for idempotent calls, a per-account circuit breaker, timeouts, bounded downloads and a daily egress cap (default 900 GiB, `PINAKES_DAILY_EGRESS_BYTES`).
- **Storage pool** shows display name, free space, last API success, last token refresh and last problem per account, Google API usage, and which files live on each account.
- **Check files on Drive** compares an account's folder with the database (in use, queued, orphaned, foreign, missing). Orphans older than 24 hours can be deleted after a password confirmation.
- **Move data off** (drain) and **Rebalance**: restart-safe jobs that copy encrypted chunks without decrypting them, verify them against Google's MD5 and switch files atomically.
- Owner notification bell: accounts needing reconnection, outages, full or nearly full accounts, blocked uploads, garbage-collection failures, missing chunks.

### Uploads, recovery and reliability
- Chunk reservations left by a crash are released at startup.
- Upload sessions are idempotent: choosing the same file again resumes it after a failure or page reload. A taken name is refused before any data is sent.
- Recovery bundles are consistent snapshots with per-collection checksums and the migration list, and now include the (still sealed) credential vault.
- `pinakes restore --dry-run` validates a bundle; an interrupted restore blocks startup until it is re-run with the same bundle; newer or corrupted bundles are refused.
- `pinakes backup` writes an encrypted bundle for scheduled backups.

### Security and deployment
- Content-Security-Policy and related headers; sign-ins and failed sign-ins are in the security log.
- Credential vault is opt-in (Settings), with copy and an *Open Google sign-in* link; nothing is submitted to Google automatically.
- Containers: read-only root, no capabilities, `no-new-privileges`, memory limits, rotating logs.
- Settings are validated at startup.
- `make deploy` keeps the previous image and a database dump before upgrading; `make rollback` restores the image. The CasaOS icon no longer depends on the host address.
- `pinakes version`; the version is also reported to the Owner in metrics.
- New docs: DEPLOYMENT, SECURITY, TROUBLESHOOTING, PRODUCTION_CHECKLIST, INITIAL_SETUP, ACCOUNT_REAUTHORIZATION, BACKUP_AND_RECOVERY (renamed from RECOVERY).

## Before 0.9.0

Development milestones, not released separately:

- **M4** — encrypted recovery bundles and restore; MongoDB authentication with a least-privilege app user; single-app CasaOS packaging; password change, Owner reset and CLI reset.
- **M3** — multi-account pool with projected-fill placement and physical reservations; ranged reads; share links with password, expiry and download limit; credential vault; security log; pool and sharing UI.
- **M2** — encrypted storage engine (chunk format v1), Google Drive provider, resumable verified uploads, garbage collection; dashboard UI.
- **M1** — users, sessions, roles, quotas; English UI with Turkish.
- **M0** — project foundation.
