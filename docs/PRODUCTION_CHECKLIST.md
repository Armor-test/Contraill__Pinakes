# Production checklist

Go through this list before trusting Pinakes with data. Pinakes keeps files only on the Drive accounts you connect: keep another copy of anything irreplaceable.

## Host

- [ ] The host is updated, has a stable LAN or Tailscale address, and its clock is synchronized (OAuth and TLS depend on it).
- [ ] Disk space for MongoDB: about 1 KB per stored chunk, plus the pre-upgrade dumps in `/DATA/AppData/pinakes/backups`.
- [ ] `/DATA/AppData/pinakes/data` (master key) is mode 0700, owned by uid 65532. Files in `/DATA/AppData/pinakes/secrets` are mode 0400 (`mongo_root_password` owned by uid 999, `mongo_app_password` by 65532).
- [ ] Nothing is published to the internet unless you chose to: MongoDB has no published port, and no Tailscale Funnel or open router port points at 8080.

## Installation

- [ ] Installed with `make deploy` (CasaOS) or `make up` (Compose). `sudo docker ps` shows `pinakes` and `pinakes-mongo` as *healthy*.
- [ ] `docker exec pinakes /pinakes version` prints the expected release.
- [ ] `PINAKES_COOKIE_SECURE=true` if the app is served over HTTPS (Tailscale Serve); `false` only for plain-HTTP LAN use.
- [ ] `PINAKES_FAKE_DRIVE` is **not** set.
- [ ] The first account was registered by you and shows the Owner role. Registration is closed again (Settings → Server).

## Google

- [ ] The Google Cloud project and OAuth client are your own. The consent screen is **In production**, not *Testing*, so tokens don't expire after 7 days.
- [ ] No billing account is attached to that project (see [GOOGLE_OAUTH_SETUP.md](GOOGLE_OAUTH_SETUP.md#api-quotas-and-costs)).
- [ ] Every storage account is one you control and reserve for Pinakes. Your primary personal Google account is **not** connected.
- [ ] **Storage pool** shows every account *healthy*, with the expected email, display name and capacity.
- [ ] **Check files on Drive** on each account reports no missing chunks.

## Backups

- [ ] A recovery bundle was downloaded (Settings → Recovery bundle) and stored **off the server**, with its passphrase kept somewhere else.
- [ ] Scheduled backups with `pinakes backup` are set up, and copies leave the host ([BACKUP_AND_RECOVERY.md](BACKUP_AND_RECOVERY.md#scheduled-backups)).
- [ ] A restore was rehearsed: `restore --dry-run` on the latest bundle succeeds.

## Verification

- [ ] Upload, download and delete a file larger than 64 MiB. Check that a video seeks (Range) and that the download's checksum matches the original.
- [ ] If sharing is enabled: a password-protected link works from another device, and stops working after it's revoked.
- [ ] The notification bell is empty. **Google API usage** shows calls and no unexpected errors.
- [ ] `make rollback` is understood, and the pre-upgrade dump exists after the next upgrade.

## Ongoing

- Make a new recovery bundle after adding accounts or large amounts of data.
- Act on notifications: reconnect accounts that need it, and drain accounts before removing them.
- Read `CHANGELOG.md` before upgrading; it lists migrations.
