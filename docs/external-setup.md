# External setup

This document records the identifiers that Cotask has in external services.
None of them is a secret.

## Apple

| Item | Value |
|---|---|
| iOS bundle id | `com.gumpw.cotask` |

The bundle id is set in `apps/ios/project.yml`. The keychain service of the
auth token (`apps/ios/Cotask/Networking/TokenStore.swift`) is the same value.

## Google Cloud

Project: `cotask-gumpw`. OAuth clients are in Google Auth Platform → Clients.

| Client | Client ID |
|---|---|
| iOS (bundle id `com.gumpw.cotask`) | `391507242444-d1mht2tcdu03mibo2j2itblfceclmoe1.apps.googleusercontent.com` |

The iOS app gets the client ID and its URL scheme (the reversed client ID,
`com.googleusercontent.apps.391507242444-d1mht2tcdu03mibo2j2itblfceclmoe1`)
from `apps/ios/Config/Cotask.xcconfig`. `Config/Google.local.xcconfig`
overrides them (see `Config/Google.local.xcconfig.example`).

The server must accept the iOS client ID: add it after the web client ID in
`COTASK_GOOGLE_CLIENT_IDS` (see `deploy/README.md`).
