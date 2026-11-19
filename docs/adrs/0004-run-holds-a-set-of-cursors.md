# A run holds a set of cursors

Status: Accepted

The run state stores a set of cursors, not one cursor. The first version of the engine creates only one cursor for each run. The data model, the store and the step handler interface accept more than one from the start.

The reason is the planned management of many agents: a `parallel` step kind will give work to more than one role at the same time. With one cursor in the schema and in each handler signature, that change touches the engine core, the persistence and each step kind. With a set, it adds one step kind.

The cost is small: handlers receive the cursor they act on as a parameter, and the queries for "where does this run wait" return a list.
