# Pinakes

Self-hosted, multi-user file storage that pools several Google Drive accounts into one encrypted store. Files are split into 64 MiB chunks and encrypted on your server (AES-256-GCM) before they ever reach Google. Each Drive only ever sees opaque `.pnk` objects.

> **Status:** early development (milestone M2: encrypted storage on a single Drive). Keep a copy of anything you store here somewhere else.

## Features so far

- Multi-user accounts: a one-time setup token creates the first owner, registration is closed by default, and every user has a personal quota.
- Encrypted, resumable chunked uploads with end-to-end SHA-256 verification, plus verified downloads.
- Google Drive connection over OAuth with the narrow `drive.file` scope. Pinakes can only see files it created.
- Garbage collection for deleted files and abandoned uploads.
- Recovery bundle export (master key and metadata), protected by the owner's password.
- Web UI in English, with Turkish selectable in Settings.

## Quick start (Docker)

```sh
make up        # app + MongoDB replica set on http://localhost:8080
docker compose logs app | grep setup_token   # use it to create the owner in the web UI
```

To connect Drives, set `PINAKES_GOOGLE_CLIENT_ID` and `PINAKES_GOOGLE_CLIENT_SECRET` (see [Google OAuth](#google-oauth)).

## Development

The only hard requirement is Docker. CI runs these same targets.

```sh
make test      # Go unit + Mongo integration tests, gofmt/vet, web lint/build, OpenAPI lint
make e2e       # Playwright against a throwaway stack (own volumes, port 8081)
make test-unit # quick Go tests without Docker (Mongo tests are skipped)
```

### Laptop + remote runtime (e.g. a Raspberry Pi with CasaOS)

Builds and tests run on the fast machine; the app runs on the remote host, which only needs Docker.

```sh
make test-remote-db REMOTE=<ssh-host>  # Go tests locally, throwaway Mongo on the host via SSH tunnel
make deploy         REMOTE=<ssh-host>  # cross-compile arm64, ship, install/update the CasaOS app (port 8080)
make e2e-remote     REMOTE=<ssh-host>  # throwaway stack on the host (port 8081), Playwright locally
```

`make deploy` installs Pinakes as a CasaOS app under `/var/lib/casaos/apps/pinakes`, with data in `/DATA/AppData/pinakes`. If `~/.config/pinakes/google-oauth.env` exists, it is copied to the host as a root-only `secrets.env`.

For backend-only work you can also run `cd backend && go run ./cmd/pinakes` with `cd web && npm run dev`; Vite proxies `/api` to `:8080`.

## Configuration

| Variable | Default | |
|---|---|---|
| `PINAKES_ADDR` | `:8080` | listen address |
| `PINAKES_MONGO_URI` | `mongodb://localhost:27017/?directConnection=true` | must point at a replica set |
| `PINAKES_MONGO_DB` | `pinakes` | |
| `PINAKES_DATA_DIR` | `/data` | holds `master.key`; **back it up** (Settings → Recovery bundle) |
| `PINAKES_WEB_DIR` | empty | built SPA to serve |
| `PINAKES_PUBLIC_URL` | `http://localhost:8080` | base URL browsers use; the OAuth redirect is derived from it |
| `PINAKES_GOOGLE_CLIENT_ID` / `_SECRET` | empty | enables connecting Drives |
| `PINAKES_SETUP_TOKEN` | random, logged at start | one-time token for creating the owner |
| `PINAKES_COOKIE_SECURE` | `true` | set to `false` only for plain-HTTP LAN access |
| `PINAKES_CLIENT_IP_HEADER` | empty | e.g. `CF-Connecting-IP` behind Cloudflare |
| `PINAKES_DEFAULT_QUOTA_BYTES` | `5368709120` (5 GiB) | quota for newly registered users |

## Google OAuth

1. In Google Cloud, create a project, enable the **Google Drive API**, and configure the consent screen (External, scope `https://www.googleapis.com/auth/drive.file`).
2. Create an OAuth client of type **Web application** with the redirect URI `<PINAKES_PUBLIC_URL>/api/v1/drive/callback`.
3. Google accepts plain `http://` redirects only for `localhost`. Until Pinakes is served over HTTPS, connect Drives through an SSH tunnel: run `ssh -L 8080:localhost:8080 <server>` and open `http://localhost:8080`.
4. While the consent screen is in **Testing** mode, add your Google accounts as test users. Refresh tokens then expire after 7 days. Publishing requires an HTTPS home page and privacy policy (planned together with the custom domain).

## Documentation

[ARCHITECTURE.md](ARCHITECTURE.md) · [DECISIONS.md](DECISIONS.md) · [TASKS.md](TASKS.md) · API: [backend/api/openapi.yaml](backend/api/openapi.yaml)

## Acknowledgements

Design ideas (Drive quota probing, upload failover) were informed by [SFree](https://github.com/siberianbearofficial/sfree) (MIT). No code was copied.
