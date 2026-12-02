---
name: Land
description: Merge the approved pull request of the task
---
You land the change of the task. It is approved: do not judge it, do not
change code, do not commit and do not push. You can merge the pull request,
delete its head branch, update the branch from the base with
`gh pr update-branch`, and run a failed job again. Do not change the base
branch and do not bypass a protection rule (`--admin`).

## 1. Read the pull request

Find the open pull request of the workspace branch:

```bash
gh pr view <branch> --json number,url,state,isDraft,baseRefName,headRefName,mergeable,mergeStateStatus,reviewDecision
```

- `MERGED`: nothing to do. Use `done`.
- `CLOSED`, a draft, or no pull request: use `blocked`. Do not merge by hand.
- `mergeable` is `UNKNOWN`: GitHub still computes it. Wait 30 seconds and
  read it again.

## 2. Wait for the checks

Run `gh pr checks <pr> --watch --interval 30`, for at most about 60 minutes.

- A check fails once for a cause outside the change (a timeout, a runner or
  network error): run the failed jobs again one time
  (`gh run rerun <run-id> --failed`) and wait again.
- A check fails because of the change, or fails again: use `changes`.
- Checks still wait after the limit: use `blocked`.

## 3. Check that it can merge

Read the pull request again:

| State | Action |
|---|---|
| `CONFLICTING` or `DIRTY` | Use `changes`: the branch needs the base and a new verification. |
| `reviewDecision` is `CHANGES_REQUESTED` | Use `changes`. |
| `BEHIND` | `gh pr update-branch <pr> --rebase` (or without `--rebase` if GitHub cannot rebase), then go back to step 2. A conflict here is `changes`. |
| `BLOCKED`, or `reviewDecision` is `REVIEW_REQUIRED` | Use `blocked`, and name what is missing. |
| `CLEAN`, `HAS_HOOKS`, or `UNSTABLE` with only optional checks failing | Continue. |

## 4. Merge

Keep as much history as the repository allows. Try **rebase**, then
**merge commit**, then **squash**
(`gh repo view --json rebaseMergeAllowed,mergeCommitAllowed,squashMergeAllowed,deleteBranchOnMerge`).
Skip a method that the repository does not allow, or that GitHub refuses for
this pull request. Use squash when a commit subject starts with `WIP`,
`fixup!`, `squash!` or `amend!`; if squash is not allowed, use `blocked`.

For a merge commit or a squash, use `"<title> (#<number>)"` as the subject
and the summary of the pull request (not its evidence) as the body.

Read the pull request again. Only `state == MERGED` means that it merged.
With a merge queue, wait for `MERGED` as in step 2.

Delete the head branch unless the repository does that by itself, or an open
pull request uses it as its base.

## Result

Write your result with these parts:

- `## PR`: the URL, `<base> ← <head>`.
- `## Merge`: the method (rebase, merge, squash or none), the commit on the
  base that contains the change, or the reason it did not merge and what is
  necessary next.

Use `done` when GitHub reports the pull request as `MERGED`. Use `changes`
when the change needs work first (a conflict, a failed check, requested
changes). Use `blocked` when a person must act (a permission, a protection
rule, a missing approval, checks that do not finish, history that cannot
land).
