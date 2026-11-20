# Architecture

Pinakes is a self-hosted, multi-user application that uses several Google Drive accounts as one encrypted storage pool. It is a single Go binary plus MongoDB, with a React web UI served by the same binary.

```
 Browser (React SPA)            same origin, HttpOnly session cookie, CSP 'self'
        │
        ▼
 ┌──────────────────────────── Go binary (cmd/pinakes) ────────────────────────────┐
 │ api        routes, auth, sessions, fresh-password window, CSRF (Sec-Fetch/Origin),│
 │            rate limits, validation, JSON; every route is in api/openapi.yaml      │
 │   │                                                                              │
 │ storage    Engine: chunking, AES-256-GCM segments, placement and reservations,   │
 │   │        downloads with Range, GC, reconciliation, drain/rebalance jobs         │
 │   │        guard: quota-unit rate limits, retries, circuit breaker, egress cap    │
 │   │        Pool: per-account Drive clients from sealed OAuth tokens               │
 │   ├───────────────┬──────────────────┐                                           │
 │ store (MongoDB)   keys               drive                                        │
 │ metadata, quotas, master key, HKDF   Provider (Google, Fake) + Connector (OAuth)  │
 │ manifests, jobs   purposes, Argon2id                                              │
 │ recovery: snapshot export, checksummed bundles, resumable restore                 │
 └──────────────────────────────────────────────────────────────────────────────────┘
        │                                         │
   MongoDB 8 (single-node replica set)     Google Drive accounts (drive.file scope)
```

## Packages

| Path | Contents |
|---|---|
| `backend/cmd/pinakes` | Entry point and CLI: serve (default), `version`, `healthcheck`, `backup`, `restore [--dry-run]`, `recovery-decrypt`, `reset-password` |
| `backend/internal/api` | HTTP layer. All routes are in `Server.Routes()`, and a contract test requires each one to be in `backend/api/openapi.yaml` |
| `backend/internal/storage` | `Engine` (uploads, downloads, GC, reconciliation, jobs), `guard` (limits around every Drive call), `Pool` (Drive clients) |
| `backend/internal/store` | MongoDB repositories, indexes and migrations (recorded in `settings.migrations`, each runs once) |
| `backend/internal/drive` | `Provider` (upload, download, range, delete, quota, list, MD5), error classes, `Connector` (OAuth with PKCE), in-memory fakes for tests |
| `backend/internal/format` | Chunk format v1 |
| `backend/internal/keys` | Master key, HKDF-derived keys per purpose, passphrase envelopes |
| `backend/internal/recovery` | Recovery bundle export and restore |
| `backend/internal/auth` | Password hashing, tokens, rate limiter |
| `backend/internal/config` | `PINAKES_*` settings, validated at startup |
| `web/` | React 19 + Vite + TypeScript SPA (English and Turkish), Playwright E2E in `web/e2e` |

## Responsibilities

**drive.Provider** stores opaque, already-encrypted objects and knows nothing about files, users or keys. It maps provider errors to a few classes:

| Class | Meaning |
|---|---|
| `ErrAuth` | Google rejected the grant (`invalid_grant` and similar) |
| `ErrUnavailable` | Network failures, timeouts and 5xx responses |
| `ErrRateLimited` | Google asked for fewer requests |
| `ErrQuotaExceeded` | The account has no room |
| `ErrNotFound` | The object doesn't exist |

**guard** wraps every Provider call the engine makes:

- token buckets per account and per Google project, counted in Drive quota units,
- truncated exponential backoff with jitter for idempotent calls, within a retry budget,
- a circuit breaker per account,
- bounded concurrent downloads,
- the daily egress cap,
- metrics.

**storage.Engine**

- **Uploads.** Splits plaintext into chunks, encrypts and verifies them, and places each chunk on the account with the lowest projected fill, with an atomic physical reservation.
- **Downloads.** Decrypts on read, including HTTP Range requests that touch only the needed 1 MiB segments.
- **Background work.** Runs garbage collection, Drive reconciliation and the drain and rebalance jobs.

**store** is the source of truth for metadata, manifests, quotas, sessions and jobs. MongoDB must be a replica set: quota reservation, upload completion, deletions and chunk switches are multi-document transactions, and the recovery export is a snapshot read. `store.Connect` refuses a standalone server.

**api** trusts nothing from the browser. Every request is authorized on the server: file ownership, the Owner role, and the fresh-password window for sensitive actions. Public share requests are checked again on every request.

## Storage format (v1)

- A file is split into 64 MiB chunks; each chunk is one Drive object named `<file id>-<chunk index>.pnk`.
- A chunk is a sequence of 1 MiB segments, each sealed with AES-256-GCM under the file's random DEK. The associated data binds the format version, the file ID, the chunk index, the segment index and a final-segment flag. Reordering, truncating, swapping chunks between files or moving segments is therefore detected.
- The DEK is sealed with a key derived from the master key (HKDF purpose `dek-wrap`), bound to the file ID. OAuth tokens (`oauth-token`), the credential vault (`credential-vault`) and share unlocks (`share-unlock`) use their own derived keys.
- Memory use does not depend on file size: uploads stream through encryption into Drive, and downloads stream segment by segment.

## Accounts, capacity and jobs

An account has two separate states:

- **auth:** `OK` or `AUTH_REQUIRED`,
- **storage:** `ACTIVE`, `FULL`, `DRAINING` or `DISABLED`.

The status shown in the UI is derived from these, plus temporary throttling and outages. Reconnecting matches the Google account ID, so an account is never duplicated and a wrong account is refused.

Capacity is the latest Google quota report plus `unaccountedBytes` (chunks written since that report) plus `reservedBytes` (chunks being written now), with 256 MiB of headroom. Reservations only live for one chunk upload and are cleared at startup.

Drain and rebalance are persistent jobs, at most one active at a time. Each moved chunk follows the same sequence:

1. copy it without decryption,
2. compare it with Google's MD5 of the copy,
3. switch the file to the copy in one transaction,
4. leave the old object to the garbage collector.

## Recovery

A recovery bundle is a snapshot of the metadata collections, with per-collection SHA-256 checksums and the applied migrations. It also carries the master key, and is encrypted with a passphrase (Argon2id + AES-256-GCM).

Restore runs in this order:

1. validate the bundle (`--dry-run` stops here),
2. mark the database as restoring,
3. load the data,
4. re-run the migrations,
5. clear the mark.

An interrupted restore keeps the app from starting until it is re-run with the same bundle.

## Tests

| Layer | Command | What runs |
|---|---|---|
| Unit | `make test-unit` | Go tests without Docker (MongoDB tests are skipped) |
| Integration | `make test` | In containers: gofmt/vet, Go tests against a real replica set (`PINAKES_REQUIRE_MONGO=1` turns skips into failures), web lint/build, OpenAPI lint |
| E2E | `make e2e` | Playwright against a throwaway stack with simulated Google consent and in-memory Drives (`PINAKES_FAKE_DRIVE=1`) |
| CI | `.github/workflows/ci.yml` | `make test` and `make e2e` on every push |

Tests never contact Google. Drive behaviour, including faults, is simulated with `FakeDrive` and `FakeConnector`.

Design decisions and their reasons are recorded in [DECISIONS.md](DECISIONS.md) (in Turkish).
