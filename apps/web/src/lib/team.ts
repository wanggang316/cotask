/**
 * The team of the requests of the API client. The team route sets it before
 * its pages render, so that every team-scoped request names the team.
 */
let currentTeam: string | null = null;

export function getCurrentTeam(): string | null {
  return currentTeam;
}

export function setCurrentTeam(id: string | null): void {
  currentTeam = id;
}

const LAST_TEAM_KEY = "cotask.lastTeam";

/** The slug of the team that the user used last, for a URL without a team. */
export function getLastTeam(): string | null {
  try {
    return localStorage.getItem(LAST_TEAM_KEY);
  } catch {
    return null;
  }
}

export function setLastTeam(slug: string): void {
  try {
    localStorage.setItem(LAST_TEAM_KEY, slug);
  } catch {
    /* ignore */
  }
}

/** The longest slug that the server accepts. */
export const MAX_TEAM_SLUG = 24;

/** Makes a slug from the name of a team, as the server does. */
export function teamSlugOf(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, MAX_TEAM_SLUG)
    .replace(/-+$/, "");
}

/** Lower-case words of letters and digits joined by a hyphen, 2 to 24 long. */
export function validTeamSlug(slug: string): boolean {
  return slug.length >= 2 && slug.length <= MAX_TEAM_SLUG && /^[a-z0-9]+(-[a-z0-9]+)*$/.test(slug);
}
