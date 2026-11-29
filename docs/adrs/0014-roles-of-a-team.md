# The roles of a team

Status: Accepted

ADR 0013 made the team the tenant and stored a role for each member. This decision says what each role can do, and how the server enforces it.

## The matrix

| Action | owner | admin | member |
|---|---|---|---|
| Delete the team; make someone owner; change or remove an owner | yes | no | no |
| Manage members (change the role to admin or member, remove), the name and slug of the team, the GitHub App and Lark bindings | yes | yes | no |
| Project settings: the state table and its states, workflows, the owner agent and its settings, repositories | yes | yes | no |
| Create a project | yes | yes | yes |
| Create, edit and move tasks; write in rooms; add files | yes | yes | yes |
| Delete a task or a project; change the name, description, color, icon or status of a project | yes | yes | only its creator |
| Edit or delete a skill | yes | yes | only its creator |
| Leave the team | yes | yes | yes |
| Agents and machines | not decided here (S6) | | |

A forbidden action is 403. A resource of another team stays 404 (ADR 0013): the team check runs before the role check.

## Rules

- A team always has an owner. A change that removes the last owner (a new role, a removal, leaving) is 409.
- Tasks, projects and skills record `created_by`. Rows from before this decision get the first owner of their team. The skills that ship with cotask get the first owner of the team, so a member cannot edit them.
- An agent acts with the role of the user whose machine runs it: its turn token selects the team of its task, and the role of that user in the team applies.
- Read access does not depend on the role. A member sees the settings of a project; the web app shows them read-only.
- A member sees the GitHub installations of the team, but not the URL that installs the App, because the setup gives a new installation to the team of that URL.

## Removing a member

The removal of a member and a member who leaves are one transaction:

1. The agents of the user that the team uses are found: the owner of a project, the handler of a state, a role of a workflow, the agent of a Lark binding, or an agent with a job on a task of the team that has not ended.
2. Their jobs on the tasks of the team are cancelled. The runs of those tasks then ask for attention.
3. They are removed from the projects, states, workflow roles and Lark bindings of the team.
4. Each of them that no other team of the user uses is archived. Agents still belong to the user, not to the team (until S6), so an agent that another team of the user uses stays active for that team.
5. The membership is deleted.

Tasks assigned to the user stay assigned. Machines and machine tokens belong to the user and do not change: the user can be a member of other teams.

## Deleting a team

Only an owner deletes a team. The delete removes the projects, tasks, labels, skills, workflows and integrations of the team (the foreign keys cascade). The jobs of its tasks are cancelled and kept without a task, so that a daemon sees the cancel and the history of an agent keeps the job. Files in the storage are not removed, as for a deleted project.

## Where the checks are

- `requireRole(min)` in the router refuses a route by role. It covers the team, member and project-setting routes.
- `canManageTeam`, `canManageCreated` and `canChangeMember` in `server/internal/httpapi/permissions.go` cover the checks that depend on the resource: the creator, or the role of the target member. The store calls `canChangeMember` (as a `store.MemberRule`) in the transaction that changes or removes the member, so the check sees the role at the time of the write.
- The last-owner rule is in the store, in the transaction of the change.

## Rejected

- A role check in each handler. Copies drift; the router shows the rule of a route in one line.
- Archive every agent of a removed member. Until agents belong to a team, that stops the work of the user's other teams.
- Let the creator of a project change its settings. The matrix keeps project settings for owners and admins; a member who creates a project asks an admin to set up its state table and owner.
