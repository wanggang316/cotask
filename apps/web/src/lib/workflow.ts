import type { ProjectWorkflow, Workflow } from "@cotask/core";

/**
 * The workflow that starts in each state of a project, by lower-case state
 * name. A state that is not in the map waits for a person.
 */
export function triggersByState(
  enabled: ProjectWorkflow[],
  library: Workflow[],
): Map<string, Workflow> {
  const byId = new Map(library.map((w) => [w.id, w]));
  const out = new Map<string, Workflow>();
  for (const pw of enabled) {
    const w = byId.get(pw.workflowId);
    if (!w) continue;
    // A tracked workflow only ends work on a task that agents already
    // touched; it does not start for a new task.
    for (const state of w.definition.on.states) out.set(state.toLowerCase(), w);
  }
  return out;
}

/** Whether a workflow starts by itself when a new task enters its state. */
export function startsForNewTask(w: Workflow | undefined): boolean {
  return !!w && !w.definition.on.tracked;
}
