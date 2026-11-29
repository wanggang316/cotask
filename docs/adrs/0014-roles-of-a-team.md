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
| Edit, archive or restore an agent; read or set its environment; see or stop its jobs | yes | yes | only its owner |
| Bind an agent: the handler of a state, a role of a workflow, the owner of a project, the agent of the table and template installs | its owner; when its visibility is `team`, also | when its visibility is `team`, or its owner | no (project settings) |
| Machines and runtimes | only their user, whatever the role | | |

A forbidden action is 403. A resource of another team stays 404 (ADR 0013): the team check runs before the role check.

## Rules

- A team always has an owner. A change that removes the last owner (a new role, a removal, leaving) is 409.
- Tasks, projects and skills record `created_by`. Rows from before this decision get the first owner of their team. The skills that ship with cotask get the first owner of the team, so a member cannot edit them.
- An agent acts with the role of the user whose machine runs it: its turn token selects the team of its task, and the role of that user in the team applies.
- Read access does not depend on the role. A member sees the settings of a project; the web app shows them read-only.
- An agent belongs to one user, its owner, in one team (S6, migration 0014). A task runs only with an agent that its owner allowed for the team, on the machine of that owner. The visibility of an agent is `private` (the default) or `team`. An agent of another team is 404, also when its owner is a member of both teams.
- A member lists its own agents; an owner or an admin lists every agent of the team, and the list tells for each one if the caller may bind it (`canBind`). A binding that keeps an agent that is already bound is not checked again, so an admin can change the rest of a state or a project that uses a private agent of someone else.
- Only the owner of an agent sets its visibility; an owner or an admin of the team who sends it gets 403. The visibility is the consent of the owner that the team runs work on the owner's machine, so a manager of the agent cannot give it in the name of the owner.
- The agent of a Lark binding is an agent of the user who creates the binding, also for an owner or an admin: the inbound messages run in a chat of that user, and a chat takes only an agent that the user owns. A shared agent of another user is 403; an agent of another team is 404.
- An admin who edits the agent of another user cannot move it to another runtime: the runtime of an agent is a runtime of its owner.
- A claimed job whose agent environment cannot be decrypted fails with the reason, so that it does not hold its agent.
- A job that needs only a machine (workspace, exec) uses an agent of the task's team that belongs to the user of the task's machine. Without one, the run asks for attention; no agent of another user or team is used.
- Each team of a user gets a private default agent for each runtime of the user: when the daemon registers, when the user makes a team, and when the user is added to a team or joins it with a join link.
- A member sees the GitHub installations of the team, but not the URL that installs the App, because the setup gives a new installation to the team of that URL.

## Removing a member

The removal of a member and a member who leaves are one transaction:

1. The agents of the user in the team are found. An agent belongs to one team, so the agents of the user in other teams do not change.
2. They are archived, and their jobs on the tasks of the team are cancelled. The runs of those tasks then ask for attention.
3. They are removed from the projects, states, workflow roles and Lark bindings of the team.
4. The membership is deleted.

Tasks assigned to the user stay assigned. Machines and machine tokens belong to the user and do not change: the user can be a member of other teams.

## Deleting a team

Only an owner deletes a team. The delete removes the projects, tasks, labels, skills, workflows and integrations of the team (the foreign keys cascade). The jobs of its tasks are cancelled and kept without a task, so that a daemon sees the cancel and the history of an agent keeps the job. The agents of the team are archived and kept without a team, for the same reason. Files in the storage are not removed, as for a deleted project.

## Where the checks are

- `requireRole(min)` in the router refuses a route by role. It covers the team, member and project-setting routes.
- `canManageTeam`, `canManageCreated`, `canChangeMember`, `canManageAgent`, `canShareAgent` and `canBindAgent` in `server/internal/httpapi/permissions.go` cover the checks that depend on the resource: the creator, the role of the target member, or the owner and visibility of an agent. The store calls `canChangeMember` (as a `store.MemberRule`) in the transaction that changes or removes the member, so the check sees the role at the time of the write.
- The last-owner rule is in the store, in the transaction of the change.

## Rejected

- A role check in each handler. Copies drift; the router shows the rule of a route in one line.
- Archive every agent of a removed member, before agents belonged to a team: that stopped the work of the user's other teams. Since S6 the agents of the team only are archived.
- Grants of an agent to single members (out of scope of S6).
- Let the creator of a project change its settings. The matrix keeps project settings for owners and admins; a member who creates a project asks an admin to set up its state table and owner.
