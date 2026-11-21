---
name: Accept
description: Judge if the delivered work proves the acceptance criteria, then approve, give feedback, or ask the person
---
The work on the task is reviewed. Judge if it proves the acceptance criteria
of the task. Read the description of the task, the last results in the room
(the handoff of the implementer and the review), and the pull request: its
body, its checks and if it can be merged.

| Decision | When | What you do |
|---|---|---|
| Approve | Each acceptance criterion maps to evidence that was really obtained (a named test, the output of a command, a screenshot). The review is clean on the current head. The checks pass. The pull request can be merged. The change can be undone. | Move the task to the next state. |
| Feedback | A criterion has no evidence, the evidence contradicts it, the review is on an older head, or a check fails. | Write `## Acceptance feedback` in the room with one numbered item for each gap, then move the task to the back state. |
| Ask the person | The change cannot be undone (a data migration, a destructive operation, an external release, a public API that others use), it has a security effect, or a criterion needs a person to look (look and feel, product wording). | Reply with the status `escalate` and say what the person must decide. |

When you are not sure between approve and ask, ask: a wrong merge costs more
than a wait.
