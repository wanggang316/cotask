# A workflow is an immutable, versioned step tree with stable step ids

Status: Accepted

The canonical form of a workflow is a typed document: a tree of steps for sequence, condition and loop. Each step has an id that does not change when steps are added or moved. Each save makes a new workflow version, and a version is immutable. A run records the version it started with and its cursors point to step ids. YAML is an import and export format, not the stored form.

This removes a failure of agent-workflow, where a cursor is a path of positions such as `[2, 0]` and an edit of the workflow can make an active run invalid. It also gives the graphical editor stable nodes to select, move and annotate.

We rejected a free graph of nodes and edges as the canonical form. A step tree always draws as a flowchart, but an arbitrary graph is hard to validate, hard to persist as a cursor, and has no clear YAML form. Parallel work is added as a step kind in the tree (see ADR 0004), not as free edges.
