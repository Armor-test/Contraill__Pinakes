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

The saved Drive sign-in vault is included, still encrypted with the master key inside the encrypted bundle. What a bundle **doesn't** contain: sign-in sessions, uploads in progress, share links and the security log. After a restore, users sign in again and share links need to be recreated.

## Restoring onto a fresh installation (CasaOS)

The drill below has been run end to end. Use a **fresh** installation: restore refuses a database that already has users, Drives or files.

1. Install Pinakes (`make deploy REMOTE=<host>` or the CasaOS app) and let it start once. Don't create an owner.
2. Stop the app container. Leave MongoDB running:

   ```sh
   sudo docker stop pinakes
   ```

3. Run the restore with the same image, volume and network as the app:

   ```sh
   sudo docker run --rm -i --network pinakes_default \
     -v /DATA/AppData/pinakes/data:/data \
     --env-file /DATA/AppData/pinakes/secrets.env \
     -e PINAKES_MONGO_USERNAME=pinakes_app \
     -e PINAKES_MONGO_URI='mongodb://mongo:27017/?replicaSet=rs0' \
     -e PINAKES_RECOVERY_PASSPHRASE='<your bundle passphrase>' \
     pinakes:local restore < pinakes-recovery-YYYYMMDD-HHMMSS.json
   ```

   `secrets.env` holds the MongoDB passwords of the new installation; restore runs as the app user, which may only read and write the `pinakes` database. The old installation's database password is not needed, because the bundle carries data, not database users.

   The command prints what it restored. It installs the bundle's master key. The fresh install's own unused key is kept as `master.key.unused-<time>`; nothing was encrypted with it, so you can delete it later.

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
