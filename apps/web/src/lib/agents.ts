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
