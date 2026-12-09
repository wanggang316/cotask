# Issue detail: before and after (PR #110)

iPhone 17 Pro simulator (iOS 26.2), light and dark.

- BEFORE: branch `composer-scroll-glass` at `a774628` (server and iOS app).
- AFTER: branch `issue-detail-polish` at `fafcc9a` (head `2766051` merged with `main`; server and iOS app).

Shots:

- `a`: top of the issue (title, properties, description, roles, pull requests).
- `b`: middle of the activity (comment, field changes, move, turns, owner message, delivery).
- `c`: pull request cards and the end.
- `after-light-menu-*.png`: the Status, Priority and Assignee menus.
- `compare-<mode>-<shot>.png`: before | after.

Seed: `seed/seed1.sh` (user, agents, project with the state table, issue) and
`seed/seed2.sh` (Codex reviewer on In Review, room events inserted in the
database, pull request row; `1` also makes the field changes through
`PATCH /tasks/{id}`). Both servers got the same seed. The AFTER server
records the field changes as `field_changed` events; for the BEFORE server
the same field values were written to the task row without events, so the
property chips at the top match.

Known problem: the BEFORE build freezes (main thread at 100% CPU) when the
issue page scrolls about 190 pt down, with any of these scroll methods (drag,
fling, "scroll to the end"). So `before-*-b.png` and `before-*-c.png` show the
frame where it froze, not the middle and the end. The AFTER build does not
freeze.

## Second round: `2eba741`

`after2-<mode>-<shot>.png`: AFTER server and app built from `2eba741`, same seed.

The `2eba741` build froze again in the long-scroll check (main thread at
100% CPU about 150 pt down, as the BEFORE build did). `after2-*-b-frozen.png`
and `after2-*-c-frozen.png` show the frame where it froze. Cause, found by
local builds: `ScrollEndMarker` (onAppear/onDisappear sets `atEnd`) is the
last row of the `LazyVStack`; with the new one-line pull request rows, the
marker flips between visible and hidden in a loop. With the
`pullRequestLine` change reverted, or with the marker out of the
`LazyVStack`, it does not freeze. `after2-*-b.png` and `after2-*-c.png` come
from a local build of `2eba741` with the marker moved out of the
`LazyVStack` (not committed). That build shows no scroll-to-end button
after the top, because a marker outside the lazy stack appears at once, so
it is not the fix.
