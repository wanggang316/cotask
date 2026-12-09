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

## Third round: `24c3053`

The `24c3053` build still freezes on the first drag down (main thread at
100% CPU; the sample is in the preference and geometry code of
`ComposerKit.swift`, `reportsScrollEnd` / `ScrollEndObserver`).
`after3-light-b-frozen.png` is that frame. With the writes to `atEnd`
removed, it does not freeze, so the loop is: `atEnd` changes, `RoomView`
renders its body again, the `LazyVStack` lays out its rows again and its
estimated height moves by more than the thresholds, and `atEnd` changes back.

`after3-local-fix.patch` (not committed) keeps `atEnd` in an `@Observable`
object that only a small view with the button reads, so a change of
`atEnd` does not render `RoomView` again. With it: no freeze in long drags
and flings up and down; the button hides at the end, shows again after a
scroll up, and its tap scrolls to the end. `after3-light-a/b/c.png` and
`after3-dark-b.png` come from `24c3053` with this patch; it does not change
what the page shows.

## Fourth round: `2bd9d11`

The `2bd9d11` build froze on the first drag down in every run. Sample: the
main thread updates the view graph without end (layout of the safe area
inset and the geometry of `reportsScrollEnd`). One cause:
`ScrollEndObserver` reads `state.atEnd` in `onPreferenceChange`, which makes
the observer depend on it.

- `after4-local-fix.patch`: the observer reads an untracked copy of the
  value. Better, but it still froze in 3 of about 14 runs.
- `after4-vstack.patch`: `VStack` in place of `LazyVStack` for the issue
  page, no other change. No freeze in 9 runs (drags and flings up and down);
  the button hides at the end, shows after a scroll up, and its tap scrolls
  to the end.

`after4-light-b.png` and `after4-dark-c.png` come from `2bd9d11` with
`after4-vstack.patch`. The channel and the chat session pages were not
checked.

## Fifth round: `2a8ead2`

No freeze on the issue page in 5 runs of drags and flings up and down
without a patch. But the scroll-to-end button never hid at the end: on
iOS 26.2 at the end of the page the scroll geometry was contentOffset.y 778,
containerSize.height 653, contentSize.height 1561, contentInsets top 116 and
bottom 105. `containerSize` already excludes the insets, so
`contentOffset.y + containerSize.height - contentInsets.bottom` is 1326 and
never reaches 1501. `after5-end-formula.patch` uses
`visibleRect.maxY >= contentSize.height - 60`; with it the button hides at
the end, shows after a scroll up, and its tap scrolls to the end (2 full
runs, no freeze). `after5-light-b.png` is from that build. The chat session
and the channel were not checked.

## Sixth round: `b6de01d`

No local patch. Issue page: 2 full runs, no freeze; the button hides at the
end, shows after a scroll up, and its tap scrolls to the end.

`seed/seed3.py` adds a chat session with 40 messages and 40 events in the
channel of the project. Chat session (in a sheet, so no pull past the top):
slow and fast scrolls up and down, no freeze, the button works the same way.
Channel: 2 runs of 8 slow scrolls up, flings to the top and to the end, slow
scrolls down; no freeze, and the button works the same way.
`after6-chat.png` and `after6-channel.png` show the middle of each page.
