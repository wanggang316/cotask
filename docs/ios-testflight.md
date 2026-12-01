# iOS TestFlight builds

`.github/workflows/ios-testflight.yml` builds the iOS app (`apps/ios`, scheme `Cotask`, bundle ID `com.gumpw.cotask`, team `HC438T2B8P`) on a GitHub-hosted macOS runner and uploads it to TestFlight. The lane is `apps/ios/fastlane/Fastfile`.

It is for internal testing. It never submits a build for review and never creates apps, groups, certificates or profiles. The internal group "Cotask Internal" has access to all builds, so a processed build reaches its testers without a group change.

## Run

Actions → **iOS TestFlight** → **Run workflow** on `main`. Runs are serial.

The run:

1. Generates the Xcode project with XcodeGen.
2. Takes the next build number: one above the latest build of the app on App Store Connect and at least the `CFBundleVersion` of `Cotask/Info.plist`. The runner changes only its working copy; nothing is committed. To start a new marketing version, change `CFBundleShortVersionString` in `project.yml`.
3. Imports the distribution certificate into a temporary keychain, installs the profile, and sets manual signing on the Release configuration of the `Cotask` target.
4. Archives the Release configuration (API `https://cotask.gumpw.com/api`), uploads it, and waits until App Store Connect has processed it.

## Secrets

| Name | Value |
|---|---|
| `ASC_KEY_ID` | App Store Connect API key ID (a low-role team key that can upload builds and read TestFlight) |
| `ASC_ISSUER_ID` | App Store Connect issuer ID |
| `ASC_KEY_P8_BASE64` | The `.p8` key file, base64 encoded |
| `IOS_DIST_CERT_P12_BASE64` | The Apple Distribution certificate with its private key, as a `.p12` file, base64 encoded |
| `IOS_DIST_CERT_PASSWORD` | Password of that `.p12` |
| `IOS_APPSTORE_PROFILE_BASE64` | The App Store provisioning profile "cotask AppStore" for `com.gumpw.cotask`, base64 encoded |

Encode a file with `base64 -i <file> | tr -d '\n'`. The workflow passes the secrets to the Fastlane step only and never prints them.
