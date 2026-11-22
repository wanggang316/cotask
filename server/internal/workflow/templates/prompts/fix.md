The reviewer found issues in your change for task ${{ task.identifier }}.

### Review

${{ deliveries.review.body }}

Fix each finding in the workspace, or explain in the handoff why a finding is
wrong. Verify again, commit, and push if the branch has a remote. Then deliver
the handoff again with `## Changes`, `## Verification` and
`## Open questions`. Use `done` when every finding is handled, `blocked` when
you cannot continue.
