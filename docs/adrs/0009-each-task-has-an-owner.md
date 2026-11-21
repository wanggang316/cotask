# Each task has an owner that connects the person and the agents

Status: Accepted

Each exception of a run went to the person: a blocked agent, a turn limit, a review that does not converge. The person also had to write the spec with a dispatcher, approve each merge, and pass each remark to the correct agent. The task is the one place where people and agents work, and it needs one party that is responsible for it.

Each task has an owner. The owner is an agent, set for the project. It is not a step of the process. It has one session for the life of the task, and events wake it:

| Event | What the owner does |
|---|---|
| A person writes in the room | Answers, updates the spec, creates a sub-task, or tells the handler |
| The task enters a state whose handler is the owner | Follows the skill of that state, for example clarification in Backlog or acceptance in Reviewed |
| A run asks for attention | Takes over: retries, changes the spec, moves the task, or splits it |
| A task goes back too many times | Decides how to break the loop |
| A sub-task is done | Checks if the parent can continue |

The owner acts with the same commands as a person: it edits the task, writes in the room, moves the task, resolves an attention, and creates sub-tasks. It ends each turn with a reply and a status: `handled`, `waiting` (it asked the person a question), or `escalate`.

The person is asked only after the owner. The room status becomes "needs input" when the owner escalates, when the owner asks a question, when the owner fails, or when the same problem comes back after the owner handled it once. A state with no handler stays a gate for a person.

The owner can approve a merge by default, with a rule in its skill: the review is clean, the checks pass, and the change can be undone. A change with a data migration, an external release or a security effect goes to the person. A project can forbid the owner to move a task out of an acceptance state; the server then refuses that move.

The owner works in its own directory, not in the workspace of the task, so that it can answer while a handler works. It can read the workspace. A turn of the owner does not count against the turn limit of its agent and does not wait for it, because one agent is often the owner and a handler.

Entry into a state of the category `backlog` does not wake the owner. The first message of a person does. A task that nobody discusses costs no turn.

The dispatcher role and the draft workflow are replaced by the owner. We took the trigger model from the squad leader of Multica and the decision rules from our `shepherd-tickets` skill.
