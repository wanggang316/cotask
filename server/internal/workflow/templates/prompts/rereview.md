The implementer pushed fixes for task ${{ task.identifier }} (round
${{ state.round }}). First check each of your last findings
against the disposition in the handoff: fixed, not fixed, or the reason is
valid. Then review the new commits against the spec and the standards.
Deliver the review again with `## Standards` and `## Spec`; start
`## Standards` with one line for each earlier finding. Use `clean` only when
no Critical or Important finding is open.
