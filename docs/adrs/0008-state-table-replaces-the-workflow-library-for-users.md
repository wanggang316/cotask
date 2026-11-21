# A project configures one line for each state; the step tree becomes internal

Status: Accepted

A project had to enable workflows from a library, bind each role to an agent, and edit a step tree to change the process. That cost too much for the common case, where a person wants to say only who works in each state and what that agent must do.

A project now has a state table. Each state has one line: the handler (nobody, an agent, or the owner of the task), a skill, the next state, and the back state. The engine compiles each line into a step tree and runs it as before. The step tree, its versions and the workflow library stay in the code as an internal form. They are not a part of the normal user interface.

There is no expression and no counter in the table. A handler ends its turn with one of three verdicts, and the verdict decides where the task goes:

| Verdict | Effect |
|---|---|
| `done` | The task moves to the next state. |
| `changes` | The task moves to the back state. |
| `blocked` | The run asks for attention. The owner takes over first. |

A loop is a back state: a review that finds problems sends the task back to the state of the implementer. The engine counts how many times a task goes back from one state. After three times it asks for attention. Without this limit two agents can send a task to each other without end.

A state of the category `todo` whose next state in the table has the same handler and the same skill is one unit with it: the task moves to that state when the handler starts. This keeps the board correct (Todo, then In Progress) without a second line of configuration.

A handler keeps one agent session for each task. An agent that gets the task back continues its session.

We took this model from Multica, which has an ordered list of statuses with a handler, instructions, a next status and a back status. Multica has no limit on the number of rounds; we added one.

We rejected a pure skill approach, where one agent reads a skill and drives the full process. It gives no guarantee that a gate is respected, it keeps the state of the process in the context of an agent, and it does not work across agent vendors.
