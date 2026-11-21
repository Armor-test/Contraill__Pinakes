# Initial setup

## First start

1. Start Pinakes (`make up`, `make deploy REMOTE=<host>` for CasaOS, or your own Compose setup) and wait until the app reports healthy.
2. Open the web UI over your private address (for example `http://<server>:8080` on your LAN or Tailscale).
3. A fresh server shows **Create the owner account**. Enter a username and a password (at least 6 characters), and type the password a second time; the form is not sent until both match. Accounts have no email address: you sign in with the username.

The first account becomes the **owner**. There is no setup token, CLI step or invitation code: on a fresh installation, whoever opens the UI first becomes the owner. Keep the server private (LAN or Tailscale) until you have registered. Pinakes never opens itself to the internet.

## What the owner can do

- Manage users: open or close self-registration (closed by default), disable accounts, set quotas and reset passwords.
- Connect Google Drive accounts in **Storage pool** ([GOOGLE_OAUTH_SETUP.md](GOOGLE_OAUTH_SETUP.md)).
- Download encrypted recovery bundles ([BACKUP_AND_RECOVERY.md](BACKUP_AND_RECOVERY.md)).

The owner has **no quota limit**: they can store as much as the storage pool physically holds. Space reserved by other users' running uploads stays theirs.

## Adding more users

Open **Settings → Server → Allow new users to register**, let people register, then close registration again. New users get the default quota (`PINAKES_DEFAULT_QUOTA_BYTES`), which you can change under **Users**.

## How Pinakes decides that a server is fresh

| Situation | What you see |
|---|---|
| The database answers and holds no accounts | **Create the owner account** |
| The database holds accounts (including after a restore) | **Sign in** |
| The database is not reachable | An error with **Try again**, never the registration form |

Accounts that exist without an owner (for example after manual database edits) cannot be claimed through registration. Restore the owner from a backup, or ask an administrator with access to the server.

Restarts and redeployments never recreate or replace the owner.
