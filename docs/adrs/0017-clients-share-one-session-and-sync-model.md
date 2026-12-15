# Clients share one session and sync model

Status: Accepted

The iOS app learned its rules for expired logins, unsent messages and lost streams one fix at a time (COT-49, COT-51), and the web app had none of them: a late 401 of an earlier login signed out the new one, `EventSource` could not see a 401 and reconnected forever with an expired token in its URL, and a retried channel message could arrive twice. This decision states the rules once, for every client.

## Decision

**Session.** A request remembers the login that sent it.

- A 401 for a login that is no longer current (a late answer after a new sign-in) is dropped: no error, no sign-out.
- The first 401 of the current login marks it expired and clears the token, once; later 401s of the same login report nothing. A request sent without a token reports nothing.
- A write bound to a login and a team stops, and shows no error, when either changes before it is sent or answered.
- The auth gate consumes the expiry once and resets the stores.
- A stream's 401 goes through the same path as a REST 401.

iOS keeps two generations in `APIClient` (`loginID`, `sessionID`). The web client compares the token that got the 401 with the current token.

**Outbox.** A message that a person writes shows at once and stays on the device until the server has it.

- It has a client id; the first message of the person with that id wins, a repeat changes nothing and wakes no one, and `GET` at the same path is its receipt:
  - channel: `POST|GET /projects/{id}/channel/messages/{clientId}` (ADR 0015), answers `{accepted, event}`;
  - room: `POST|GET /tasks/{id}/room/messages/{clientId}`, answers `{accepted, event}`; only a person sends with a client id;
  - chat: `POST|GET /chat/sessions/{id}/messages/{clientId}`; the client id becomes the id of the message, so a repeat returns the same turn (200 instead of 201), and an id of another session is a conflict (409).
- A client id is up to 64 letters, digits, dashes and underscores. The ids live in the payload of the event or as the id of the chat message, so no migration was needed.
- `failed`: the server surely has no message (offline, an upload failed, 400/401/403/404/413). Retry sends it again.
- `unknown`: the server may have it (a timeout, a 5xx, the app closed while sending). Retry reads the receipt first and sends again only when the server has none, with the same id.
- A file that is up keeps its id; a retry does not upload it again.
- A message belongs to the person and the team that wrote it and is never sent under another login. One message of a channel sends at a time. A channel read drops the messages that it already shows.
- iOS keeps the outbox in files per person and project; the web app in IndexedDB, which holds the files too, or in memory where IndexedDB is missing.

**Streams.** Every server-sent events stream follows one state machine (`StreamConnection` on iOS, `openStream` in `@cotask/core`).

- Every reopen reads the snapshot again, because events are lost while the stream is down. A store that reads the snapshot itself on open skips the first.
- A loss pauses 1, 2, 4 … 30 seconds with ±20 % jitter. Only a connection that stayed open 10 seconds starts the pauses again.
- No bytes for 45 seconds (the server sends a keepalive every 15) closes a half-open connection.
- The app coming to the foreground, the page becoming visible, or the network coming back reconnects at once, without a pause.
- 401 ends the stream through the session rules; any other 4xx reads the snapshot once and ends it.
- The web app reads streams with `fetch`, so the token is in the Authorization header, not in the URL, and the team in the team header. The chat stream resumes with `Last-Event-ID`.

## Consequences

- The web app sends channel, room and chat messages through the outbox. A new chat's first message, which also creates the session, does not use it yet.
- Each rule has a test on both clients: `StreamConnectionTests`, `ListenProjectsTests` and `ChannelSendTests` on iOS; `packages/core/test` (vitest) on the web, plus an e2e test of an unsent channel message.
