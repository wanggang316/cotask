import type { Agent, Runtime } from "@cotask/core";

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

/**
 * A machine and what runs on it. The server registers one runtime for each
 * agent CLI of a machine; a machine is all the runtimes of one daemon id.
 */
export interface MachineGroup {
  daemonId: string;
  name: string;
  /** The kind of the machine (macbook, mac-mini, server, ...) and its OS; empty when not known. */
  kind: string;
  os: string;
  /** The runtimes of the user on the machine; empty for a machine of another user. */
  runtimes: Runtime[];
  agents: Agent[];
  online: boolean;
  /** The machine belongs to the user, who can rename or disconnect it. */
  mine: boolean;
}

/**
 * Puts the runtimes and the agents together by machine: the machines of the
 * user first, in the order of their runtimes, then the machines of the agents
 * that others share with the team.
 */
export function groupByMachine(runtimes: Runtime[], agents: Agent[]): MachineGroup[] {
  const groups = new Map<string, MachineGroup>();
  for (const r of runtimes) {
    let g = groups.get(r.daemonId);
    if (!g) {
      g = { daemonId: r.daemonId, name: r.name, kind: "", os: "", runtimes: [], agents: [], online: false, mine: true };
      groups.set(r.daemonId, g);
    }
    g.kind ||= r.deviceKind;
    g.os ||= r.deviceOs;
    g.runtimes.push(r);
    g.online ||= r.status === "online";
  }
  for (const a of agents) {
    // An agent from an older server has no daemon id: its runtime stands in.
    const key = a.daemonId || `runtime:${a.runtimeId}`;
    let g = groups.get(key);
    if (!g) {
      g = { daemonId: key, name: a.runtimeName, kind: "", os: "", runtimes: [], agents: [], online: false, mine: false };
      groups.set(key, g);
    }
    g.kind ||= a.machineKind;
    g.os ||= a.machineOs;
    g.agents.push(a);
    if (!g.mine) g.online ||= a.runtimeStatus === "online";
  }
  return [...groups.values()];
}
