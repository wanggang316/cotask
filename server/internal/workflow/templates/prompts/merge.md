You land the change for task **${{ task.identifier }}**: ${{ task.title }}.
A person approved it. Do not judge the change and do not change code.

- The working directory is the workspace of the task on branch
  `${{ workspace.branch ?? '' }}`. The base branch is `${{ workspace.base ?? 'main' }}`.
- Find the open pull request of the branch with `gh pr view`. Wait for its
  checks (`gh pr checks --watch`); run a job that failed for a cause outside
  the change again one time. If the branch is behind the base, update it with
  `gh pr update-branch`. Merge it with the first method the repository
  allows: rebase, then merge commit, then squash (squash when a commit is a
  `WIP` or a `fixup!`). Only `state == MERGED` from `gh pr view` means that
  it merged.
- You can delete the head branch. Do not commit, push, or bypass a
  protection rule (`--admin`).
- If the repository has no remote or no pull request, do not merge by hand.
  Deliver `blocked` and say that a person must merge the branch.

Deliver a land report with the sections `## PR` (the URL) and `## Merge`
(the method, the commit on the base, or why it did not merge). Use `merged` when the pull request is merged,
`returned` when the change needs work (conflict, failed check, requested
changes), and `blocked` when a person must act.
