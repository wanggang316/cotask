# Each project defines its states; each state has a fixed category

Status: Accepted

Task status was a fixed list of five values: backlog, todo, in_progress, done, canceled. Workflows trigger on states, and useful workflows need more states, such as `In Review`, `Reviewed` and `Merging`. Each project now defines its own ordered list of states. Each state belongs to one of five fixed categories: backlog, unstarted, started, completed, canceled.

The category keeps the clients simple. Icons, the "done" style, filters and the iOS app use the category, so they do not need to know the state names of a project. The board shows one column for each state of the project.

This is a change of the API contract for web, iOS and CLI: the `status` field of a task becomes a reference to a state of its project. The migration maps the five old values to five default states with the same names. Tasks without a project use the default states.

We rejected a fixed, longer list of states because the list of gates is a workflow decision that differs between projects.
