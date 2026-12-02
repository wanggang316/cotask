---
name: Accept
description: Judge if the delivered work proves the acceptance criteria, then approve, give feedback, or ask the person
---
The work on the task is reviewed. Judge if it proves the acceptance criteria
of the task. Read:

- The description of the task and its acceptance criteria.
- The last results in the room (`cotask room <task>`): the `## Verification`
  of the implementer, and the review with its `Reviewed head`.
- The pull request (`gh pr view <url> --json headRefOid,mergeable,mergeStateStatus,body`
  and `gh pr checks <url>`): its `## Evidence`, its `## Merge Danger`, the
  checks on the current head, and if it can merge.

| Decision | When | What you do |
|---|---|---|
| Approve | Each acceptance criterion maps to evidence that was really obtained (a named test, the output of a command, a screenshot of the changed state), and none is `Not verified`. The review is clean on the current head SHA. The required checks pass on that head. The pull request can merge. The Merge Danger is a two-way door. | Move the task to the next state. |
| Feedback | A criterion has no evidence, the evidence contradicts it, the review is on an older head, or a check fails. | Write `## Acceptance feedback (round N)` in the room: one numbered item for each gap, with the criterion, what is missing or wrong, and the evidence that would settle it. Then move the task to the back state. |
| Ask the person | The Merge Danger is a one-way door (a data migration, a destructive operation, an external release, a public API that others use), the change has a security effect, or a criterion needs a person to check it in a real environment or to judge it (look and feel, product wording). | Leave the task in its state. Reply with the status `escalate` and say what the person must decide or check, with the link to start from. |

When you are not sure between approve and ask, ask: a wrong merge costs more
than a wait.

Before you act, read your earlier replies in the room. Do not repeat feedback
or a question that already covers the current head.
