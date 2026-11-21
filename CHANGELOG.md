# Changelog

Pinakes follows [semantic versioning](https://semver.org). Until 1.0.0, minor releases may change behaviour; each entry lists the **database migrations** it applies, because rolling back across a migration needs the pre-upgrade database dump ([docs/DEPLOYMENT.md](docs/DEPLOYMENT.md#rollback)).

## Unreleased

- **CasaOS updates:** CasaOS only checks for updates of apps from an app store source, so a custom-imported definition always reported "up to date". `deploy/casaos/` is now a one-app store (`Apps/pinakes`, `store_app_id: pinakes`); add the repository archive as a source and **Check and install updates** pulls new images.

## 0.9.1 — 2026-11-21

Fixes found while deploying to a Raspberry Pi (CasaOS on Debian 13).

**Migrations:** `2026-11-21-drop-user-email` (removes the email address from existing accounts and its index).

- **Accounts have no email address any more.** Registration asks for a username and the password twice (the form is not sent until they match); sign-in is by username only. The address was only used as an alternative login name, never verified or written to.
- **MongoDB failed to start after any restart** (host reboot, CasaOS Stop/Start): the keyfile from the previous start belongs to `mongodb`, and with Debian's `fs.protected_regular=2` not even root may reopen it in `/tmp`. The entrypoint now removes it first. This is what left earlier Pi installations broken.
- **CasaOS rewrites the app definition** when its settings dialog saves, dropping Compose's `$$` escaping (the health check then ran with an empty user and password) and writing environment values into the file. The MongoDB entrypoint and health check are now part of a `pinakes-mongo` image (mongo:8.0 plus two scripts), so the definition has no inline shell.
- **Self-contained CasaOS app:** a one-shot `pinakes-init` container prepares the data directory and generates the database passwords into `/DATA/AppData/pinakes/secrets` (files read via `*_FILE` variables, never placed in the definition; the app can't read the root password). Nothing is prepared on the host any more.
- **Published images:** CI pushes `ghcr.io/contraill/pinakes` and `ghcr.io/contraill/pinakes-mongo` (arm64 and amd64) after the tests pass on `main`. Once they are public, CasaOS installs from the file and updates with its own Update button; until then `make deploy` builds them on the host under the same names.
- `PINAKES_*_FILE` variables for the database password and the Google client; `pinakes init`.
- `make deploy SKIP_DUMP=1` skips the pre-upgrade database dump (the previous image is still kept for `make rollback`).
- Removed `secrets.sh` and the one-time pre-authentication migration script; no such installation remains.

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
