# Screenshots of PR #112 (agent-icons-activity)

Build: `4e0857a` (server and iOS app). Simulator: iPhone 17 Pro, iOS 26.2.
Each shot has a `-light` and a `-dark` file. The app appearance is set with
the launch argument `-appearance light|dark`.

- `issue-a-activity-*`: the activity of the issue. Agent marks (Claude, Codex),
  the PR cards with the GitHub state pill (Open, Merged), and the
  checks failed / checks passed / merged rows with the Octicons.
- `issue-b-pull-requests`: top of the issue, with the Pull requests list and
  its state pills.
- `issue-c1-composer-over-content`: the message box with page content behind
  it (frost and the fade to the bottom edge).
- `issue-c2-composer-multiline`: three lines of text; the + and send buttons
  stay at the bottom.
- `chat-d-composer*`: the message box of the chat sheet, empty and with three lines.
- `channel-e-composer*`: the message box of the bot channel of the project.
  The bot is "working" in the seed, so the right button is Stop.

Seed (`seed/`): `seed1.sh` (user, Claude agent, project, issue),
`seed2.sh` (Codex reviewer, field changes, activity with PR #110 merged
and PR #112 open), `seed3.py` (chat session and channel events).
`ShotsTests.swift` is a local UI test target (not in the PR) that logs in,
moves through the pages and takes the shots; `run.sh <light|dark>` runs it
and exports the attachments.
