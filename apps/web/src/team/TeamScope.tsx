import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { QueryClientProvider, useQuery, type UseQueryResult } from "@tanstack/react-query";
import { Navigate, useLocation, useNavigate, useParams } from "react-router-dom";
import type { Team } from "@cotask/core";
import { api } from "@/lib/api";
import { useAuth } from "@/auth/AuthContext";
import { newQueryClient, rootQueryClient } from "@/lib/queryClient";
import { getLastTeam, setCurrentTeam, setLastTeam } from "@/lib/team";
import { useFilterStore } from "@/store/useFilterStore";
import { useUIStore } from "@/store/useUIStore";

/** The route of the page to create a team. */
export const NEW_TEAM_PATH = "/new-team";

/** The path of a page of a team; "/" is the issues of the team. */
export function teamPath(slug: string, path = "/"): string {
  return `/t/${slug}${path === "/" ? "" : path}`;
}

/** The teams of the user. The list is outside the cache of a team. */
export function useTeams(): UseQueryResult<Team[]> {
  const { user } = useAuth();
  return useQuery(
    {
      queryKey: ["teams", user?.id ?? ""],
      queryFn: () => api.teams.list(),
      enabled: !!user,
    },
    rootQueryClient,
  );
}

export function invalidateTeams(): Promise<void> {
  return rootQueryClient.invalidateQueries({ queryKey: ["teams"] });
}

/** Writes a changed team into the cached lists of teams. */
export function putTeam(team: Team): void {
  rootQueryClient.setQueriesData<Team[]>({ queryKey: ["teams"] }, (list) =>
    list?.map((t) => (t.id === team.id ? { ...t, ...team } : t)),
  );
}

/** The team that the user used last, or the first team. */
export function defaultTeam(teams: Team[]): Team | undefined {
  const last = getLastTeam();
  return teams.find((t) => t.slug === last) ?? teams[0];
}

const TeamContext = createContext<Team | null>(null);

/** The team of the page. Only a page under a team route can use it. */
export function useTeam(): Team {
  const team = useContext(TeamContext);
  if (!team) throw new Error("useTeam must be used inside a team route");
  return team;
}

/** Makes the path of a page in the team of the page. */
export function useTeamPath(): (path?: string) => string {
  const { slug } = useTeam();
  return useCallback((path = "/") => teamPath(slug, path), [slug]);
}

export function TeamLoading() {
  return (
    <div className="atmosphere flex h-dvh items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
      <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
      Loading…
    </div>
  );
}

function TeamsError({ error }: { error: unknown }) {
  return (
    <div className="atmosphere flex h-dvh items-center justify-center p-4 text-[13px] text-[var(--color-danger-fg)]">
      Could not load your teams: {error instanceof Error ? error.message : String(error)}
    </div>
  );
}

/**
 * Sends a URL without a team (from before teams, or "/") to the same page in
 * the last used team, or to the page that creates the first team.
 */
export function TeamRedirect() {
  const teams = useTeams();
  const location = useLocation();
  if (teams.isPending) return <TeamLoading />;
  if (teams.isError) return <TeamsError error={teams.error} />;
  const team = defaultTeam(teams.data);
  if (!team) return <Navigate to={NEW_TEAM_PATH} replace />;
  return <Navigate to={teamPath(team.slug, location.pathname) + location.search} replace />;
}

/**
 * The route `/t/:teamSlug/*`: it finds the team of the slug and gives its
 * pages the team. A team that gets a new slug keeps its pages under the new
 * slug. Another unknown slug goes to the default team.
 */
export function TeamScope({ children }: { children: ReactNode }) {
  const { teamSlug = "" } = useParams();
  const teams = useTeams();
  const location = useLocation();
  // The team that the scope showed last, with its slug at that time.
  const shown = useRef<{ id: string; slug: string } | null>(null);
  if (teams.isPending) return <TeamLoading />;
  if (teams.isError) return <TeamsError error={teams.error} />;
  const team = teams.data.find((t) => t.slug === teamSlug);
  if (!team) {
    const rest = location.pathname.replace(/^\/t\/[^/]+/, "") || "/";
    const renamed = teams.data.find((t) => t.id === shown.current?.id && t.slug !== shown.current?.slug);
    const fallback = renamed ?? defaultTeam(teams.data);
    if (!fallback) return <Navigate to={NEW_TEAM_PATH} replace />;
    return <Navigate to={teamPath(fallback.slug, rest) + location.search} replace />;
  }
  shown.current = { id: team.id, slug: team.slug };
  // A new key for each team: the pages of the old team unmount, and nothing
  // of their state reaches the new team.
  return (
    <TeamProvider key={team.id} team={team}>
      {children}
    </TeamProvider>
  );
}

/**
 * Gives the pages the team, and a query cache of their own: the cache of a
 * team holds only the data of that team, so a switch shows no data of the
 * old team.
 */
function TeamProvider({ team, children }: { team: Team; children: ReactNode }) {
  // The API client must name the team before the first request of a page,
  // so this runs in the render, before the effects of the children.
  setCurrentTeam(team.id);
  const [client] = useState(newQueryClient);
  const navigate = useNavigate();
  // A link from a page of another team names the room to open, as
  // ?room=<task id>. It is read once: the effect can run again (strict
  // mode) after the parameter is gone from the URL.
  const [linkedRoom] = useState(() => new URLSearchParams(window.location.search).get("room"));
  useEffect(() => {
    setLastTeam(team.slug);
    // Back and forward can change the team without the switcher.
    resetTeamSelections();
    // The linked room opens after the reset, which would close it.
    if (linkedRoom) useUIStore.getState().openRoom(linkedRoom);
    const params = new URLSearchParams(window.location.search);
    if (params.has("room")) {
      params.delete("room");
      const search = params.toString();
      navigate({ search: search ? `?${search}` : "" }, { replace: true });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [team.slug]);
  return (
    <TeamContext.Provider value={team}>
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    </TeamContext.Provider>
  );
}

/**
 * Clears the selections that name the projects, labels and tasks of a team.
 * The switcher calls it before it changes the team.
 */
export function resetTeamSelections(): void {
  useFilterStore.setState({ scope: { kind: "all" }, labels: [] });
  useUIStore.setState({ roomTaskId: null, taskModal: { mode: "closed" } });
}
