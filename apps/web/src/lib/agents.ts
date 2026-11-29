import type { Agent } from "@cotask/core";

/** The agent to offer first: one whose machine is online, if there is one. */
export function defaultAgent(agents: Agent[]): Agent | undefined {
  return agents.find((a) => a.runtimeStatus === "online") ?? agents[0];
}

/** The text of an agent in a selection list. */
export function agentLabel(a: Agent): string {
  const where = a.runtimeName ? ` on ${a.runtimeName}` : "";
  const offline = a.runtimeStatus === "online" ? "" : ", offline";
  return `${a.name} (${a.provider}${where}${offline})`;
}

/**
 * The agents that a picker offers: the agents that the user may bind to the
 * work of the team, and the agent that is bound now, so that the picker
 * keeps showing it.
 */
export function bindableAgents(agents: Agent[], current?: string | null): Agent[] {
  return agents.filter((a) => a.canBind || (!!current && a.id === current));
}

/** The agents of the user: a chat talks only to an agent of the user. */
export function ownAgents(agents: Agent[], userId: string | undefined): Agent[] {
  return agents.filter((a) => a.ownerId === userId);
}
