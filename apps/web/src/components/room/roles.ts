/**
 * The color of a role in a room. The roles of the template workflows have
 * fixed colors; any other role gets a stable color from its name.
 */
const KNOWN: Record<string, string> = {
  dispatcher: "#2f62f0",
  owner: "#2f62f0",
  implementer: "#f2704a",
  reviewer: "#22b573",
  merger: "#5b8bff",
  bot: "#14b8a6",
};

const PALETTE = ["#f59e1b", "#8b5cf6", "#14b8a6", "#ec4899"];

export function roleColor(role: string): string {
  if (KNOWN[role]) return KNOWN[role];
  let h = 0;
  for (let i = 0; i < role.length; i++) h = (h * 31 + role.charCodeAt(i)) >>> 0;
  return PALETTE[h % PALETTE.length];
}

/** The key of the owner in the roles of a room. */
export const OWNER_ROLE = "owner";

export interface RoleInfo {
  /** What the role does: its label in a state table project, or its key. */
  name: string;
  agentName: string;
  /** The provider of the agent, for its brand mark. */
  agentProvider?: string;
}

/** The display name and the agent of each role of a room, by role key. */
export function roleInfo(
  roles: { role: string; agentName: string; agentProvider?: string; label: string }[],
): Map<string, RoleInfo> {
  return new Map(
    roles.map((r) => [r.role, { name: r.label || r.role, agentName: r.agentName, agentProvider: r.agentProvider }]),
  );
}
