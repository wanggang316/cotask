/**
 * The color of a role in a room. The roles of the template workflows have
 * fixed colors; any other role gets a stable color from its name.
 */
const KNOWN: Record<string, string> = {
  dispatcher: "#3b6fe0",
  owner: "#3b6fe0",
  implementer: "#d97757",
  reviewer: "#5fa873",
  merger: "#6c8fe0",
  bot: "#4aa3a3",
};

const PALETTE = ["#e5934b", "#b06ad8", "#4aa3a3", "#d85a8a"];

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
}

/** The display name and the agent of each role of a room, by role key. */
export function roleInfo(
  roles: { role: string; agentName: string; label: string }[],
): Map<string, RoleInfo> {
  return new Map(roles.map((r) => [r.role, { name: r.label || r.role, agentName: r.agentName }]));
}
