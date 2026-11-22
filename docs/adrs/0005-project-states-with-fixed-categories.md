# Each project defines its states; each state has a fixed category

Status: Accepted

Task status was a fixed list of five values: backlog, todo, in_progress, done, canceled. Workflows trigger on states, and useful workflows need more states, such as `In Review`, `Reviewed` and `Merging`. Each project now defines its own ordered list of states. Each state belongs to one of five fixed categories.

The five categories are the five old status values. The `status` field of a task stays in the API and now carries the category of the task's state. A new field, `stateId`, points to the state. Clients that know only `status` continue to work: icons, the "done" style, filters, the iOS app and the CLI. A client that writes `status` moves the task to the first state of that category in its project. The board of a project shows one column for each state; the board of all projects shows one column for each category.

A project starts with five default states that have the names of the categories. Tasks without a project have no state, only a category.

We rejected a fixed, longer list of states because the list of gates is a workflow decision that differs between projects. We rejected new category names (unstarted, started, completed) because they force a change in each client for no gain.
