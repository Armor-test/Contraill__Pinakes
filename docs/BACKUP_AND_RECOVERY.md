# Backup and recovery

Your files live on Google Drive as encrypted chunks. To read them back you need two things that live only on your Pinakes server:

- the **master key** (`PINAKES_DATA_DIR/master.key`, which is `/DATA/AppData/pinakes/data` on CasaOS), and
- the **metadata** in MongoDB: which chunks make up which file, users, quotas and Drive accounts.

The **recovery bundle** contains both. Without a bundle, losing the server means losing your files, even though Google still holds the encrypted chunks.

## Making a bundle

1. Sign in as the owner and open **Settings → Recovery bundle**.
2. Enter your Pinakes password (it is checked again before every export) and a separate **bundle passphrase** of at least 12 characters, then download the file.
3. Keep the file offline (for example on a USB stick) and the passphrase somewhere else (for example in a password manager). The bundle is encrypted with Argon2id and AES-256-GCM: the file alone is useless, and so is the passphrase alone.
4. Make a new bundle after adding Drives or large amounts of data. A bundle only describes the files that existed when it was made.

A bundle is a consistent **snapshot**: Pinakes reads the whole database at a single point in time. A file that finishes uploading during the export is either fully in the bundle, including its owner's used space, or not in it at all. Each collection carries a SHA-256 checksum and a document count. The bundle also records which database migrations had been applied, so an older Pinakes refuses a bundle it doesn't understand instead of misreading it. MongoDB keeps snapshot history for 5 minutes by default, which is far longer than an export takes on a home server.

## Scheduled backups

`pinakes backup` writes the same encrypted bundle to standard output, so a cron job on the host can keep copies. Put the passphrase in a root-only file instead of on the command line:

```sh
sudo install -m 600 /dev/null /root/pinakes-backup.env
echo 'PINAKES_RECOVERY_PASSPHRASE=<your bundle passphrase>' | sudo tee /root/pinakes-backup.env >/dev/null
# /etc/cron.d/pinakes-backup: every night at 03:30, keep 14 days
30 3 * * * root docker exec --env-file /root/pinakes-backup.env pinakes /pinakes backup > /DATA/Backups/pinakes-$(date +\%F).json && find /DATA/Backups -name 'pinakes-*.json' -mtime +14 -delete
```

Copy the files off the server regularly, because a backup that lives on the same disk dies with it. Each run is recorded in the security log as `recovery.backup`.

The saved Drive sign-in vault is included, still encrypted with the master key inside the encrypted bundle. What a bundle **doesn't** contain: sign-in sessions, uploads in progress, share links and the security log. After a restore, users sign in again and share links need to be recreated.

## Restoring onto a fresh installation (CasaOS)

The drill below has been run end to end. Use a **fresh** installation: restore refuses a database that already has users, Drives or files.

**Check first.** Adding `--dry-run` to the restore command below decrypts and validates the bundle and writes nothing. It checks the format, the key, the checksums and the version, and that the target database is empty. It then prints what a restore would load:

```sh
… ghcr.io/contraill/pinakes:latest restore --dry-run < pinakes-recovery-….json
```

1. Install Pinakes (`make deploy REMOTE=<host>` or the CasaOS app) and let it start once. Don't create an owner.
2. Stop the app container. Leave MongoDB running:

   ```sh
   sudo docker stop pinakes
   ```

3. Run the restore with the same image, volume and network as the app:

   ```sh
   sudo docker run --rm -i --network pinakes_default \
     -v /DATA/AppData/pinakes/data:/data \
     -v /DATA/AppData/pinakes/secrets:/secrets:ro \
     -e PINAKES_MONGO_PASSWORD_FILE=/secrets/mongo_app_password \
     -e PINAKES_MONGO_USERNAME=pinakes_app \
     -e PINAKES_MONGO_URI='mongodb://mongo:27017/?replicaSet=rs0' \
     -e PINAKES_RECOVERY_PASSPHRASE='<your bundle passphrase>' \
     ghcr.io/contraill/pinakes:latest restore < pinakes-recovery-YYYYMMDD-HHMMSS.json
   ```

   The secrets directory holds the MongoDB passwords of the new installation; restore runs as the app user, which may only read and write the `pinakes` database. The old installation's database password is not needed, because the bundle carries data, not database users.

   The command prints what it restored. It installs the bundle's master key.

   **If the restore is interrupted** (power cut, closed terminal), the database is marked as half-restored and the app refuses to start ("a restore was interrupted"). Run the same command again with the **same bundle**: it clears the partial data and restores from the beginning. A different bundle is refused until that happens, so two bundles never get mixed. The fresh install's own unused key is kept as `master.key.unused-<time>`; nothing was encrypted with it, so you can delete it later.

4. Start the app with `sudo docker start pinakes` and sign in with your **old** owner password.
5. Open **Storage pool**. Drive tokens come back with the bundle. If an account shows *sign-in required* (for example after the 7-day Testing expiry), reconnect it; Pinakes recognizes it by email and keeps its data.

With plain Docker Compose the same steps work with `docker compose stop app`, then `docker compose run --rm -T --no-deps -e PINAKES_RECOVERY_PASSPHRASE=… app restore < bundle.json`, then `docker compose start app`.

## Inspecting a bundle

```sh
PINAKES_RECOVERY_PASSPHRASE='<passphrase>' pinakes recovery-decrypt < bundle.json > plain.json
```

The decrypted file contains your master key in plain text. Delete it when you are done.

## Losing only the master key

If `master.key` is lost but the database survived, Pinakes refuses to start with any other key. Run `recovery-decrypt` on your latest bundle, copy its `masterKey` value into `PINAKES_DATA_DIR/master.key` (permissions `0600`, owned by the container user `65532`), and start again.
