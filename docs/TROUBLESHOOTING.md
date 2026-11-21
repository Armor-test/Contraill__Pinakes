# Troubleshooting

Start with the logs: `sudo docker logs --tail 100 pinakes` (or `docker compose logs app`). The Owner's notification bell and **Storage pool** show account problems in plain language.

## The app doesn't start

| Log message | Cause and fix |
|---|---|
| `PINAKES_… is not a whole number`, `… must be an absolute http(s) URL`, `set both PINAKES_GOOGLE_CLIENT_ID and …` | A setting is malformed. The message names it. Fix it in the app's environment (CasaOS app settings or the Compose file) or the secrets directory and start again |
| `master key does not match the one this database was created with` | `master.key` was replaced or the data directory points elsewhere. Put the original key back; if it's lost, recover it from a recovery bundle ([BACKUP_AND_RECOVERY.md](BACKUP_AND_RECOVERY.md#losing-only-the-master-key)). Never delete the database to "fix" this |
| `a restore was interrupted; run pinakes restore again with the same bundle` | A restore stopped partway. Re-run the same restore command with the same bundle; it starts over cleanly |
| `server selection error` / `not a replica set member` | MongoDB isn't ready or isn't a replica set. Check `sudo docker logs pinakes-mongo`. The health check initiates the replica set on first boot; give it a minute |
| `pinakes-mongo` keeps restarting with `/tmp/keyfile: Permission denied` | An installation from before 0.9.1: the entrypoint couldn't replace the previous start's keyfile (Debian's `fs.protected_regular`). Run `make deploy` with 0.9.1 or later |
| MongoDB exits with `Too many open files` | The `nofile` ulimit (64000) was removed from the Compose file; put it back |

## Connecting or reconnecting a Drive

| Symptom | Cause and fix |
|---|---|
| Google shows `redirect_uri_mismatch` | The redirect URI in the Google Cloud client must equal `PINAKES_OAUTH_REDIRECT_URL` exactly |
| Google refuses an `http://` address | Google only accepts `https://` or `http://localhost`. Open Pinakes through `ssh -L 8080:localhost:8080 <host>` and connect from `http://localhost:8080` ([GOOGLE_OAUTH_SETUP.md](GOOGLE_OAUTH_SETUP.md)) |
| Back in Pinakes: *Connecting the Drive failed. Try again.* | Often the consent was finished in another browser or took too long: each sign-in link is single-use, bound to the browser that started it, and expires. Start **Connect** again from the same browser |
| *Reconnect refused: Google signed in as X, but this account is Y* | Google was signed in to a different account. Choose the right one; nothing in the pool changed |
| Accounts need reconnecting every 7 days | The OAuth consent screen is in *Testing*. Publish the app ([GOOGLE_OAUTH_SETUP.md](GOOGLE_OAUTH_SETUP.md)) |

## Uploads and downloads

| Error | Meaning |
|---|---|
| *An item with this name already exists here.* | Names are unique per folder and are checked before any byte is sent. Rename or delete the existing file |
| *All connected Drives are full or busy.* / bell: *Uploads were blocked* | Every account is full, paused, signed out or temporarily unavailable. Check **Storage pool** |
| *Google Drive is not reachable right now* | Repeated network or Google failures opened the circuit for that account for a minute. It recovers on its own |
| *Today's download limit … is used up* | Daily egress reached `PINAKES_DAILY_EGRESS_BYTES` (default 900 GiB), kept below Google's 1 TB/day billing threshold. Downloads resume after midnight UTC |
| An upload stopped partway (network loss, closed tab) | Choose the same file again in the same folder: it continues from the chunks the server already has. Unfinished uploads expire after 24 hours and their space is returned |
| Login works on `localhost` but not on the LAN address | `PINAKES_COOKIE_SECURE=true` on plain HTTP: browsers drop the cookie. Use HTTPS (Tailscale Serve) or set it to `false` |

## Storage pool

| Observation | Meaning |
|---|---|
| **Check files on Drive** reports *missing* chunks | The database needs objects that aren't in the Drive folder. Common causes: the OAuth client was replaced by one from a different Google Cloud project (`drive.file` only sees files the same project created), files deleted at Google by hand, or a restore from an older bundle. Affected files fail to download instead of returning partial data |
| *orphaned* chunks | Objects nothing refers to: left by a crash, or uploaded after the bundle you restored. Those older than 24 hours can be deleted from the same panel |
| *other files (never touched)* | Files in the Pinakes folder that Pinakes didn't name; they are left alone |
| A drain or rebalance shows *Waiting* | It resumes by itself once the reason clears (space freed, account reconnected, Google reachable, uploads finished, next UTC day). **Stop** ends it; already moved chunks stay moved |
| The × (disconnect) button stays disabled after a drain | The garbage collector deletes moved chunks every few minutes; the account becomes removable when its object count reaches 0 |

## CasaOS

| Symptom | Fix |
|---|---|
| Pinakes shows as two apps or as *Legacy app (needs rebuild)* | The app definition must be the single-file form installed by `make deploy` at `/var/lib/casaos/apps/pinakes/docker-compose.yml`; CasaOS rejects long `env_file` syntax |
| After an upgrade something is wrong | `make rollback REMOTE=<host>`; see [DEPLOYMENT.md](DEPLOYMENT.md#rollback) for when the pre-upgrade database dump is also needed |

## Forgotten password

See [PASSWORD_RESET.md](PASSWORD_RESET.md). The Owner can reset other users from **Users**; a forgotten Owner password is reset with `sudo docker exec -it pinakes /pinakes reset-password <username>`.
