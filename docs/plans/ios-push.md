# Push notifications on iOS

The inbox tells a person what waits for them, but only while the app is open: the iOS app reads it every 30 seconds in the foreground. A task whose owner asks a question, or escalates, can wait for hours until the person looks. This plan sends an APNs push for those notifications.

## Scope

A push goes out for each **needs input** notification of the inbox (`notifications.type = 'needs_input'`). The store already makes one for:

- a message of the owner with the status `waiting` (it asked the person a question) or `escalate` (the person must decide or act),
- an attention event of a run (a blocked handler, a turn limit, a failed run that comes to the person),
- a question of a workflow (`input_asked`).

Comments, assignments, completions, pull requests and sub-tasks stay in the inbox only. A later change can add a per-type setting.

The push goes to the same people as the notification: the subscribers of the task, without the person who acted. Unsubscribing from a task stops its pushes too.

## Design

### Devices

`push_devices` holds one row per APNs device token: the user, the environment (`development` for a Debug build, `production` for TestFlight and the App Store), the bundle ID, and the time it was last seen. A token belongs to the user, not to a team: the push names its team.

- `PUT /api/devices` (signed in, no team) registers or refreshes the token of the device. A token that another user had moves to this user: the last sign-in on a device wins.
- `DELETE /api/devices/{token}` removes it. The app calls it at sign-out.

### Delivery

The notification is written inside the transaction of the room event. A push must not go out for an event that rolls back, so the store writes a row to `push_outbox` in the same transaction, and a worker of the server sends it after the commit:

1. The worker wakes when a transaction that queued a push commits, and every 30 seconds anyway (a restart loses nothing).
2. For each row it sends one request to each device of the user, over HTTP/2 to `api.push.apple.com` or `api.sandbox.push.apple.com` by the environment of the token, with a token-based (`.p8`) JWT that it renews every 50 minutes.
3. `410 Unregistered` and `400 BadDeviceToken` remove the device. A row whose sends all fail for another reason is tried again later, up to 5 times; then it is dropped and logged.

The payload:

```json
{
  "aps": {
    "alert": { "title": "COT-12 · Fix Safari export", "body": "Owner needs your input: which branch?" },
    "sound": "default",
    "badge": 3,
    "thread-id": "<task id>"
  },
  "teamId": "<team id>",
  "taskId": "<task id>",
  "notificationId": "<notification id>"
}
```

- `apns-collapse-id` is the task ID: like the inbox, which has one row per task, a new push of a task replaces the one before it.
- The badge is the number of unread notifications of the person in all teams.

### Configuration

| Variable | Meaning |
|---|---|
| `COTASK_APNS_KEY_ID` | Key ID of the APNs auth key |
| `COTASK_APNS_TEAM_ID` | Apple team ID (`HC438T2B8P`) |
| `COTASK_APNS_KEY` | The `.p8` key: its PEM text, its base64, or a path to the file |
| `COTASK_APNS_TOPIC` | Bundle ID; default `com.gumpw.cotask` |

Without a key the server does not send pushes and does not queue them; everything else works as before.

### iOS

- The app target gets the Push Notifications capability (`aps-environment` in `Cotask/Cotask.entitlements`).
- After sign-in and the choice of a team, the app asks for permission once (alert, badge, sound), registers for remote notifications and sends the token with `PUT /devices`. It sends it again at each launch, because a token can change.
- A tap on a push selects the team of the push, opens the Inbox tab and pushes the room of the task.
- A push that comes while the app is open shows as a banner too, and refreshes the inbox.
- Opening the app clears nothing by itself; the badge follows the inbox count the app reads.
- Sign-out deletes the token on the server first.

## Assumptions

1. Only needs-input notifications push (owner `waiting`/`escalate`, attention, workflow questions). Other inbox types do not.
2. Apple setup is done by hand, outside the repository: an APNs auth key (`.p8`) in the developer account, the Push Notifications capability on the App ID `com.gumpw.cotask`, and a new "cotask AppStore" profile in `IOS_APPSTORE_PROFILE_BASE64`. **Until the profile is regenerated, the TestFlight build fails**, because the app now has the `aps-environment` entitlement.
3. The app reports its own APNs environment: `development` for Debug builds, `production` otherwise.
4. Delivery is at least once. A crash between a send and the delete of the outbox row can send a push twice; the collapse ID hides the duplicate.
5. No quiet hours, no rate limit beyond the collapse ID, and no per-person setting for now.
6. The push says only what the inbox says: the task identifier and title, and the snippet of 200 characters that the notification already holds.

## Testing

- Go: store tests for the outbox (queued in the transaction, only for needs input, nothing without a key), the device API, and the sender against a fake APNs server (payload, headers, removal of a dead token, retries).
- iOS: unit tests for the decoding of the payload and the routing of a tap; a build on the Mac mini. A real push needs a device: Debug builds use the sandbox.
