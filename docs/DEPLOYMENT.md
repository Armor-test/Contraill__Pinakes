# Deployment and upgrades

Pinakes runs as two containers: the app (a single Go binary serving the API and the web UI) and MongoDB 8 as a single-node replica set. It needs no domain and no internet exposure.

## CasaOS (Raspberry Pi or any Linux host)

`deploy/casaos/Apps/pinakes/docker-compose.yml` is a self-contained CasaOS app: nothing has to be prepared on the host. On first start, a one-shot `pinakes-init` container gives the data directory to the app user and generates the database passwords. It never replaces them.

Every push to `main` that passes the tests publishes multi-arch images (arm64 and amd64):

- `ghcr.io/contraill/pinakes:latest`, also tagged with the version and `sha-<commit>`,
- `ghcr.io/contraill/pinakes-mongo:8.0`.

The images are public, so CasaOS installs and updates Pinakes by itself. CasaOS only checks for updates of apps that come from an app store source (a custom import always reports "up to date"), so `deploy/casaos/` is a one-app store:

1. Add the source: in CasaOS open App Store → More apps → add `https://github.com/Contraill/pinakes/archive/refs/heads/main.zip`.
2. Install Pinakes from that source. (An installation made with `make deploy` or a custom import becomes updatable as soon as the source is added, because its definition carries `store_app_id: pinakes`.)
3. Update: in the app's menu choose **Check and install updates**. CasaOS compares the `latest` digest of the `pinakes` image with the registry, pulls the images and recreates the containers on the same data. Without CasaOS, run `docker compose -p pinakes -f /var/lib/casaos/apps/pinakes/docker-compose.yml pull` on the host followed by `up -d`.

CasaOS's update action does not run `pre-upgrade.sh`; take a dump first when the CHANGELOG lists a migration (see [Upgrades](#upgrades)).

To try changes that aren't released yet, run `make deploy REMOTE=<ssh-host>` from a development machine with Go, Node and SSH access. It cross-compiles for arm64 and builds both images on the host under the same `ghcr.io/...` names, after saving the running image and a database dump (see [Upgrades](#upgrades)). It then installs the app definition (mode 0600) and starts it on port 8080 without pulling. It also writes the Google OAuth client from `~/.config/pinakes/google-oauth.env` into the secrets directory, if that file exists. A locally built image has no registry digest, so CasaOS's update check can't compare it with the registry; pull once (as above) to return to the published images.

| Path on the host | Contents |
|---|---|
| `/DATA/AppData/pinakes/data` | `master.key` (owned by uid 65532, mode 0700 directory) |
| `/DATA/AppData/pinakes/mongo` | MongoDB data |
| `/DATA/AppData/pinakes/secrets` | `mongo_root_password` (uid 999, the image's `mongodb` user, 0400; only the database container can read it), `mongo_app_password` (uid 65532, 0400), and optionally `google_client_id` / `google_client_secret` (uid 65532, 0400) |
| `/DATA/AppData/pinakes/backups` | root-only: pre-upgrade database dumps (last 3) |

CasaOS shows one app, *Pinakes*, with Start, Stop, Restart and Check and install updates. The icon is embedded in the app definition, so it doesn't depend on the host's address.

**Settings** are environment variables of the `pinakes` service, for example `PINAKES_COOKIE_SECURE` or the Google client. Change them in CasaOS's app settings or in the file. CasaOS rewrites the definition when its settings dialog saves: it writes the values into the file and resets its mode. This is harmless now, because no password lives in the definition; the database passwords are only in the secrets directory. To keep the Google client secret out of the definition too, put it in `secrets/google_client_secret` instead of the variable.

On Raspberry Pi OS and Debian for the Pi, the kernel's memory cgroup is off by default, so Docker ignores the memory limits ("Limitation discarded"); `GOMEMLIMIT` still bounds the app's heap. To enforce the limits, add `cgroup_enable=memory cgroup_memory=1` to the kernel command line and reboot.

## Docker Compose (any machine with Docker)

```sh
make up      # writes random MongoDB passwords to .env (0600) on first run, builds and starts
```

Edit `compose.yaml` or set variables in `.env` (see the configuration table in the README). Settings are validated at startup: a malformed number, URL or half-configured OAuth client stops the app with a message instead of being silently ignored.

## What is kept, always

Containers can be recreated, rebuilt or upgraded freely. Everything that matters lives on volumes or bind mounts, which no Pinakes command removes:

- the master key,
- the MongoDB data,
- the secrets.

Never run `docker compose down -v` on a real installation: `-v` deletes the named volumes of the Compose setup. The test targets (`make test`, `make e2e`) use their own project names and volumes, and never touch an installation's data.

Pinakes must run as **one** app instance per database. Chunk reservations are cleared at startup on that assumption.

## Upgrades

`make deploy` on an existing installation runs `deploy/casaos/pre-upgrade.sh` first (`make deploy SKIP_DUMP=1` keeps step 1 only, for an installation that holds no data yet):

1. The running image is tagged `pinakes:previous`.
2. The `pinakes` database is dumped with `mongodump` inside the MongoDB container, using that container's own credentials. The dump goes to `/DATA/AppData/pinakes/backups/pre-upgrade-<UTC time>.archive.gz`, and the last three are kept.

The new version then starts on the same data and applies any pending migrations. Migrations are additive and recorded, and each runs once.

The dump is a plain database copy for rolling back on the same host. It holds no master key. For disaster recovery, keep encrypted recovery bundles off the server (see [BACKUP_AND_RECOVERY.md](BACKUP_AND_RECOVERY.md)).

## Rollback

```sh
make rollback REMOTE=<ssh-host>
```

This puts `pinakes:previous` back and restarts the app. The database is left as it is. This is enough when the release you're leaving didn't add a migration: check the `CHANGELOG.md` entry, which lists migrations.

If it did, the older binary may not understand the migrated data. In that case, also restore the pre-upgrade dump. **Restoring the dump replaces the database: anything changed after the upgrade is lost.** Files uploaded since then become orphans that **Check files on Drive** can clean up.

```sh
sudo docker stop pinakes
sudo sh -c 'docker exec -i pinakes-mongo sh -c '"'"'mongorestore --quiet --drop --archive --gzip \
  -u "$MONGO_INITDB_ROOT_USERNAME" -p "$(cat "$MONGO_INITDB_ROOT_PASSWORD_FILE")" --authenticationDatabase admin'"'"' \
  < /DATA/AppData/pinakes/backups/pre-upgrade-<time>.archive.gz'
sudo docker start pinakes
```

## Hardening and limits

Both Compose files apply these settings:

- **App container:**
  - read-only root filesystem, with `tmpfs` at `/tmp`,
  - all Linux capabilities dropped and `no-new-privileges`,
  - the distroless `nonroot` user,
  - a 768 MiB memory limit, with `GOMEMLIMIT=600MiB` so the Go heap stays well inside it.
- **MongoDB:**
  - `no-new-privileges` (its entrypoint drops to the `mongodb` user),
  - a 1 GiB memory limit, with WiredTiger's cache capped at 0.25 GB,
  - not published to the host,
  - authentication with a keyFile; the app connects as `pinakes_app`, which may only read and write the `pinakes` database.
- **Logs:** both containers use Docker's `local` log driver, rotating at 10 MB with 3 files kept.

## HTTPS without exposing anything: Tailscale Serve

On a LAN, Pinakes works over plain HTTP with `PINAKES_COOKIE_SECURE=false` (the CasaOS default). For HTTPS without a domain or open ports, use [Tailscale Serve](https://tailscale.com/kb/1312/serve) on the host. It's reachable only from devices in your tailnet:

```sh
sudo tailscale serve --bg --https=443 http://localhost:8080
# → https://<host>.<tailnet>.ts.net
```

Then set:

- `PINAKES_APP_URL=https://<host>.<tailnet>.ts.net`
- `PINAKES_COOKIE_SECURE=true`

Keep `PINAKES_OAUTH_REDIRECT_URL` on `http://localhost:8080/...` and connect or reconnect Drives through an SSH tunnel, as described in [GOOGLE_OAUTH_SETUP.md](GOOGLE_OAUTH_SETUP.md). Don't use Tailscale **Funnel**, which publishes the service to the internet.

A public domain (for share links outside the tailnet) is optional and can be added later. The app, OAuth and share URLs are independent settings, and changing them never affects stored data.

## Health and monitoring

| Signal | Where |
|---|---|
| Container health | `GET /api/v1/health` (`/pinakes healthcheck` inside the image): `200` when MongoDB answers, `503 degraded` otherwise |
| Version | `docker exec pinakes /pinakes version` |
| Owner dashboard | Storage pool: account statuses, Google API usage and today's egress; the notification bell lists accounts needing reconnection, outages, full accounts, blocked uploads and missing chunks |
| Metrics | `GET /api/v1/admin/metrics` (Owner) |
| Security log | Settings → Security log |
