# External setup

This document records the identifiers that Cotask has in external services.
None of them is a secret.

## Privacy

Privacy contact for [the public policy](https://cotask.gumpw.com/privacy): `gumpwang2016@gmail.com`.

## Apple

| Item | Value |
|---|---|
| iOS bundle id | `com.gumpw.cotask` |
| APNs auth key "Cotask APNs" | Key ID `M65SJVCZX5`, team `HC438T2B8P`, Production only, topic-specific to `com.gumpw.cotask` |

The bundle id is set in `apps/ios/project.yml`. The keychain service of the
auth token (`apps/ios/Cotask/Networking/TokenStore.swift`) is the same value.

The production server sends pushes with the APNs key above
(`COTASK_APNS_KEY_ID`, `COTASK_APNS_TEAM_ID`, `COTASK_APNS_KEY` in its
environment; see `docs/plans/ios-push.md`). The key works only for the
production environment, which TestFlight and App Store builds use. A Debug
build registers in the sandbox; a local server that should push to it needs a
sandbox key of its own.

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
| Status | Testing (2026-11-30). Only the listed test users can sign in. |

To publish (In production), first serve a privacy policy page and set its URL
in Branding (COT-27).

### OAuth clients

OAuth clients are in Google Auth Platform → Clients. A person creates them in
the console; Google has no API for them. No client secret is used: the
clients send ID tokens, and the web client secret must not be stored.

| Client | Settings | Client ID |
|---|---|---|
| Web | Authorized JavaScript origins: `https://cotask.gumpw.com`, `http://localhost:5173` | `391507242444-4p77eheqs7lnb8egq9lfhoc8urnm3sbg.apps.googleusercontent.com` |
| iOS | Bundle id `com.gumpw.cotask` | `391507242444-d1mht2tcdu03mibo2j2itblfceclmoe1.apps.googleusercontent.com` |

The iOS app gets the client ID and its URL scheme (the reversed client ID,
`com.googleusercontent.apps.391507242444-d1mht2tcdu03mibo2j2itblfceclmoe1`)
from `apps/ios/Config/Cotask.xcconfig`. `Config/Google.local.xcconfig`
overrides them (see `Config/Google.local.xcconfig.example`).

The server accepts the ID tokens of the clients in `COTASK_GOOGLE_CLIENT_IDS`,
the web client first (see `deploy/README.md`). Production sets
`COTASK_GOOGLE_CLIENT_IDS=<web>,<ios>` through project-env (`cotask/prod/env`,
project-env#25).
