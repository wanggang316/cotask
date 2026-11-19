/**
 * The color of a role in a room. The roles of the template workflows have
 * fixed colors; any other role gets a stable color from its name.
 */
const KNOWN: Record<string, string> = {
  dispatcher: "#7c78e6",
  implementer: "#d97757",
  reviewer: "#5fa873",
  merger: "#6c8fe0",
};

const PALETTE = ["#e5934b", "#b06ad8", "#4aa3a3", "#d85a8a"];

export function roleColor(role: string): string {
  if (KNOWN[role]) return KNOWN[role];
  let h = 0;
  for (let i = 0; i < role.length; i++) h = (h * 31 + role.charCodeAt(i)) >>> 0;
  return PALETTE[h % PALETTE.length];
}
