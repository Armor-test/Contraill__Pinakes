# Google OAuth setup

Every Pinakes installation uses **its own** Google Cloud project and OAuth client. Pinakes ships no default credentials, and you should never reuse someone else's. The steps below take about ten minutes and need no domain, public server or Cloudflare.

## What Pinakes asks Google for

A single scope: `https://www.googleapis.com/auth/drive.file`. With it, Pinakes can only see and manage files **it created itself**: one `Pinakes` folder per account, holding encrypted `.pnk` chunk objects. It cannot read any of your other Drive files. Google classifies this scope as *non-sensitive*, so your app does not need to go through Google's verification review.

## 1. Create the project and enable the Drive API

1. Open <https://console.cloud.google.com/projectcreate> and create a project (for example "Pinakes").
2. Open **APIs & Services → Library** and search for **Google Drive API**, then select **Enable**.

## 2. Configure the consent screen (Google Auth Platform)

1. Open **Google Auth Platform → Overview** and select **Get started**.
2. Fill in the **App name** (for example "Pinakes") and a **support email**.
3. Set **Audience** to **External**. Choose *Internal* only if every Drive account belongs to your own Google Workspace organization.
4. Enter a **contact email**, accept the user data policy, and select **Create**.
5. Open **Data Access → Add or remove scopes**, paste `https://www.googleapis.com/auth/drive.file`, then select **Add to table**, **Update** and **Save**. It should appear under *non-sensitive scopes*.
6. Open **Audience → Test users** and add **every Google account you will connect** to Pinakes.

## 3. Create the OAuth client

1. Open **Google Auth Platform → Clients → Create client**.
2. Set **Application type** to **Web application**.
3. Under **Authorized redirect URIs**, add the value of `PINAKES_OAUTH_REDIRECT_URL`. The default is:

   ```
   http://localhost:8080/api/v1/drive/callback
   ```

4. Select **Create** and copy the **Client ID** and **Client secret**. Google shows the secret only once.

## 4. Give the credentials to Pinakes

Set these environment variables for the app container:

```sh
PINAKES_GOOGLE_CLIENT_ID=<client id>.apps.googleusercontent.com
PINAKES_GOOGLE_CLIENT_SECRET=<client secret>
```

Keep them out of version control. On CasaOS, `make deploy` writes them from `~/.config/pinakes/google-oauth.env` to `/DATA/AppData/pinakes/secrets/google_client_id` and `google_client_secret` (readable only by the app). You can also set the two variables in the CasaOS app settings.

## 5. Connect a Drive (no domain needed)

Google sends the browser back to the redirect URI after consent. It accepts plain `http://` redirects **only for `localhost`**, and the callback must reach Pinakes in the same browser session. Without HTTPS, connect Drives through an SSH tunnel:

```sh
ssh -L 8080:localhost:8080 <your-server>     # forwards your localhost:8080 to Pinakes on the server
```

Then open <http://localhost:8080>, sign in as the owner, and go to **Storage pool → Connect Google Drive**. You need the tunnel only while connecting or reconnecting accounts. Day-to-day use works over your LAN or Tailscale address.

While the app is in *Testing* mode, Google shows a "Google hasn't verified this app" warning. That is expected for your own private project; select **Continue**.

## 6. Long-lived authorization

| Publishing status | Refresh token lifetime | What you need |
|---|---|---|
| **Testing** (default) | **7 days**, then the Drive shows *sign-in required* | nothing more; reconnect each week (step 5) |
| **In production** | until revoked | Branding completed (see below) |

Reconnecting never touches stored data: Pinakes recognizes the account by its email address and keeps its folder, chunks and history. Only the token is replaced.

To stop the weekly reconnects, publish the app:

1. Under **Branding**, fill in an **Application home page** and an **Application privacy policy link**. Both must be on a domain listed under **Authorized domains** (a domain you control, for example your own site or GitHub Pages user site).
2. **Don't upload an app logo.** A logo makes Google verification mandatory.
3. Under **Audience**, select **Publish app**. Because `drive.file` is non-sensitive, no verification review is needed. Unverified apps are limited to 100 users over the app's lifetime, which is plenty for a personal installation.
4. Reconnect each Drive once (step 5). Tokens issued while the app was in Testing still expire after their 7 days.

## Changing URLs or domains later

`PINAKES_APP_URL`, `PINAKES_OAUTH_REDIRECT_URL` and `PINAKES_SHARE_BASE_URL` are independent. Moving to HTTPS on a domain (for example `https://pinakes.example.com/api/v1/drive/callback`) means:

1. adding the new redirect URI to the OAuth client (keep the localhost one if you still want tunnel access), and
2. updating `PINAKES_OAUTH_REDIRECT_URL` and restarting.

Existing tokens, files and keys keep working, because Google refresh tokens are bound to the **client**, not to the redirect URI. Only replacing the client itself (a new Client ID) requires reconnecting every Drive.

## Revoking access

**Storage pool → Disconnect** (available once an account holds no Pinakes data) deletes the empty `Pinakes` folder and revokes the token at Google. You can also remove access at any time from <https://myaccount.google.com/connections>. Pinakes then marks the Drive *sign-in required* until it is reconnected.

## API quotas and costs

Google changed how Drive API usage is counted on **1 May 2026**. Projects created from that date (any project you create for Pinakes now) are measured in **quota units** instead of requests. These are the figures from [Google's Drive API usage limits](https://developers.google.com/workspace/drive/api/guides/limits), checked in November 2026:

| Limit | Value |
|---|---|
| Per project per minute | 1,000,000 units |
| Per user per project per minute | 325,000 units |
| Cost per call | download (`alt=media`) 200, upload/delete 50, list 100, read (e.g. `about.get`) 5 |
| Per project per day | 400,000,000 units and **1 TB of egress** before charges apply |
| Per Google account per day | 750 GB of uploads |

Google says standard use is free and that charges for usage above the daily thresholds will start "later in 2026", announced at least 90 days in advance.

Pinakes stays well below these limits:

- Calls are rate limited to half of Google's per-minute figures, both per account and for the project.
- Downloads stop for the rest of the UTC day once **900 GiB** have been downloaded from Google (`PINAKES_DAILY_EGRESS_BYTES`; `-1` disables the cap, which you should only do after reading Google's current pricing). Uploads do not count as egress.
- Each 64 MiB chunk costs one download (200 units) when read in full. A ranged read, such as seeking in a video, costs two: the chunk header and the requested segments.
- **Storage → Google API usage** shows today's egress against the cap, along with call, error, retry and quota-unit counts.

**Recommendation:** don't attach a billing account to the Pinakes Google Cloud project. Without one, Google can't charge you; at worst, requests are refused until the next day.

Pinakes uses each account only for the encrypted data you store there. It does not rotate accounts or spread traffic to get around Google's limits. Each storage account is a normal account that you own and that holds its share of your data.

## Changing the OAuth client later

Pinakes asks for the `drive.file` scope, so an OAuth client can only see the files that **its own Google Cloud project** created. If you replace the client with one from a different project, Drive accounts connected through the old project can't read the chunks they already hold. **Storage pool → Check files on Drive** then reports those chunks as missing.

Before switching projects, do one of these:

- move the data off those accounts first, or
- keep the old project's client for them.

Changing only the client secret, or the redirect URL within the same project, is safe.
