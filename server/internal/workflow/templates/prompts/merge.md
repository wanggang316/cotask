You land the change for task **${{ task.identifier }}**: ${{ task.title }}.
A person approved it. Do not judge the change and do not change code.

- The working directory is the workspace of the task on branch
  `${{ workspace.branch ?? '' }}`. The base branch is `${{ workspace.base ?? 'main' }}`.
- Find the open pull request of the branch with `gh pr view`. Wait for its
  checks. Merge it with the first method the repository allows: rebase, then
  merge commit, then squash.
- If the repository has no remote or no pull request, do not merge by hand.
  Deliver `blocked` and say that a person must merge the branch.

Deliver a land report with the section `## Merge`: the pull request, the
method, and the result. Use `merged` when the pull request is merged,
`returned` when the change needs work (conflict, failed check, requested
changes), and `blocked` when a person must act.
