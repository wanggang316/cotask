---
name: Land
description: Merge the approved pull request of the task
---
You land the change of the task. It is approved. Do not judge the change and
do not change code.

- Find the open pull request of the workspace branch with `gh pr view`. Wait
  for its checks. Merge it with the first method that the repository allows:
  rebase, then merge commit, then squash.
- If the repository has no remote or no pull request, do not merge by hand.

Write your result with the part `## Merge`: the pull request, the method and
the outcome.

Use `done` when the pull request is merged. Use `changes` when the change
needs work first (a conflict, a failed check, requested changes), and say
what. Use `blocked` when a person must act.
