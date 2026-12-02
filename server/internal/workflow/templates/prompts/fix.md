The reviewer found issues in your change for task ${{ task.identifier }}.

### Review

${{ deliveries.review.body }}

Check each finding against the current code first. Fix a valid finding at
its root cause and prove the fix with a reproduction or a regression test.
For a finding that is not valid or already fixed, give the code, the test or
the decision that shows it. Do not make a blocking finding less severe by
yourself. Verify again, commit, and push if the branch has a remote.

Then deliver the handoff again with `## PR`, `## Verification` and
`## Adjacent issues`. In `## Verification`, write the disposition of each
finding and its evidence, so that the reviewer can check it. Use `done` when
every finding is handled, `blocked` when you cannot continue.
