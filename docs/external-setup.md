# External setup

The accounts and settings outside this repository that production needs. No key or secret is in this file.

## Google Cloud

| Item | Value |
|---|---|
| Project ID | `cotask-gumpw` |
| Project number | `391507242444` |
| Project name | cotask |
| Billing | Not linked. Google sign-in needs no billing and no API. |

### Google Auth Platform

| Item | Value |
|---|---|
| App name | cotask |
| Home page | `https://cotask.gumpw.com` |
| Privacy policy | `https://cotask.gumpw.com/privacy` (the web app serves it to visitors without sign-in) |
| Authorized domain | `gumpw.com` |
| Audience | External |
| Scopes | `openid`, `email`, `profile` only. Other scopes or a logo start a Google verification. |
| Status | TODO: In production or Testing, with the date |

### OAuth clients

The server accepts the ID tokens of these clients: `COTASK_GOOGLE_CLIENT_IDS` lists them, the web client first (see [`deploy/README.md`](../deploy/README.md)). The clients have no API, so a person creates them in the console. No client secret is used.

| Name | Type | Settings | Client ID |
|---|---|---|---|
| Web | Web application | Authorized JavaScript origins: `https://cotask.gumpw.com`, `http://localhost:5173` | TODO |
| iOS | iOS | Bundle ID `com.cotask.app` | TODO |

The iOS app reads its client ID from `apps/ios/Config/Google.local.xcconfig` (see the `.example` file). The URL scheme is the reversed client ID.
