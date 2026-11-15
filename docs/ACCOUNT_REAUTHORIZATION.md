# Drive account status and reauthorization

The owner manages Google Drive accounts under **Storage pool**. Each card shows the Google email and display name, a status, free and used space, the last successful API call, the last token refresh and the last problem Pinakes saw (as a category, never Google's raw message).

## Statuses

Pinakes tracks two separate things per account and derives the status you see from them:

- **Authorization:** `OK` or `AUTH_REQUIRED`, meaning whether Google still accepts the account's OAuth grant.
- **Storage role:** `ACTIVE`, `FULL`, `DRAINING` or `DISABLED`, meaning whether the pool may put new chunks there.

| Status | Meaning | New uploads | Reading existing files |
|---|---|---|---|
| Healthy | Everything works | yes | yes |
| Sign-in required | Google rejected the grant (`invalid_grant`) | no | no, until you reconnect |
| Temporarily unavailable | Google or the network failed repeatedly; Pinakes retries | no, for a short while | retried |
| Rate limited | Google asked Pinakes to slow down; exponential backoff | no, for a short while | yes |
| Storage full | The account has no room beyond the safety headroom | no | yes |
| Draining | Chunks are being moved off this account | no | yes |
| Disabled | You paused uploads | no | yes |

Pinakes asks you to reauthorize only when Google actually rejects the grant. If a Drive call fails with an authorization error, Pinakes first forces a token refresh. If the refresh works, the old access token was just stale and nothing changes. Network failures, timeouts and Google outages never mark an account *Sign-in required*.

## Reconnecting an account

1. Open **Storage pool**. The card shows **Sign-in required** and a **Reconnect** button.
2. Select **Reconnect**. Google opens with the account's email preselected.
3. Sign in with **that** account and allow access.
4. You return to **Storage pool** with *Drive reconnected*. The card is healthy again, and existing files are readable.

Reconnecting never creates a second entry. Pinakes identifies the account by Google's stable account ID, not by its email address, and keeps its folder, chunk mappings, counters and reservations.

**Wrong account?** If you sign in with a different Google account than the one being reconnected, Pinakes refuses the change, revokes the access that account just granted, and tells you which account it expected. Nothing in the pool changes.

You don't need to copy tokens or edit configuration files. The stored grant is replaced automatically, encrypted with the server's key.

### Without HTTPS

Google only returns to `https://` addresses or `http://localhost`. On a LAN or Tailscale installation without HTTPS, open Pinakes through an SSH tunnel for the reconnect (see [GOOGLE_OAUTH_SETUP.md](GOOGLE_OAUTH_SETUP.md)).

## While an account is disconnected

- Its metadata stays intact and nothing is deleted.
- New uploads go to other healthy accounts. If none has room, uploads report that the pool is full or that no Drive is connected.
- Files with chunks on the account remain in the file list, marked **unavailable**; downloads fail clearly instead of returning partial data.
- Garbage collection retries deletions on that account after you reconnect.

If an account can never be reconnected (for example it was deleted at Google), the files with chunks on it cannot be recovered unless another copy exists. Pinakes doesn't hide this: those files stay marked unavailable.

## Removing an account

**Disconnect** (×) is available only once an account holds no Pinakes data. It deletes the empty `Pinakes` folder and revokes the grant at Google.
