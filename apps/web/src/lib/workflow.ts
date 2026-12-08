import type { Agent, ProjectState, ProjectWorkflow, Skill, Workflow } from "@cotask/core";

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

/** Whether a project uses the state table: one of its states has a handler. */
export function hasHandlers(states: ProjectState[]): boolean {
  return states.some((s) => s.handler !== "");
}

/**
 * What happens when a task enters a state of a project that uses the state
 * table. Null for a state with no handler: nothing starts there.
 */
export function stateLineHint(state: ProjectState, agents: Agent[], skills: Skill[]): string | null {
  if (state.handler === "owner") {
    return state.category === "backlog"
      ? "The owner answers when you comment on the issue"
      : "The owner handles this state";
  }
  if (state.handler === "agent") {
    const agent = agents.find((a) => a.id === state.agentId)?.name ?? "An agent";
    const skill = skills.find((s) => s.id === state.skillId)?.name;
    return `${agent} starts to work${skill ? ` (${skill})` : ""}`;
  }
  return null;
}
