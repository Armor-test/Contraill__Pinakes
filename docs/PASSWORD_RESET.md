# Passwords and resets

Account passwords need at least **6 characters**. They are stored only as Argon2id hashes, so nobody (not even the owner) can read them; they can only be replaced.

## Change your own password

**Settings → Change password**: enter your current password and the new one twice. Your other devices are signed out; the browser you used stays signed in.

## A user forgot their password

The owner opens **Users** and selects **Reset password** next to the user. Pinakes then:

- generates a one-time **temporary password** (12 characters, shown to the owner only once),
- signs that user out everywhere, and
- records `password.reset` in the security log (without the password).

Give the temporary password to the user over a channel you trust, and ask them to change it right away under **Settings → Change password**.

## The owner forgot their password

Reset it on the server with the `reset-password` command. It runs inside the app container, which already has the database credentials.

**CasaOS (or any Docker install):**

```sh
sudo docker exec pinakes /pinakes reset-password <username>
```

The command prints a new temporary password once. Sign in with it and change it under Settings. To set a specific password instead, pass it in the environment (it must be at least 6 characters):

```sh
sudo docker exec -e PINAKES_NEW_PASSWORD='your new password' pinakes /pinakes reset-password <username>
```

With Docker Compose, use `docker compose exec app /pinakes reset-password <username>`.

The command works for any account and signs the user out everywhere. If the account is disabled, it prints a note; enable it under **Users**.

Anyone who can run commands in the container (that is, an administrator of the server) can reset passwords this way. That is intended: such a person already controls the data.

## Lost setup before the first owner existed?

If no owner exists yet, there is nothing to reset. Create the owner with the setup token from the app logs (see the README).
