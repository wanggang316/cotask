import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import type { Member, Role, Team } from "@cotask/core";
import { api } from "@/lib/api";
import { useAuth } from "@/auth/AuthContext";

export const teamKeys = {
  teams: ["teams"] as const,
  members: (teamId: string) => ["teams", teamId, "members"] as const,
};

export function useTeams(): UseQueryResult<Team[]> {
  return useQuery({ queryKey: teamKeys.teams, queryFn: () => api.teams.list() });
}

/**
 * The team of the requests. The web app does not select a team yet, so the
 * server uses the only team of the user (ADR 0013); COT-10 adds the choice.
 */
export function useCurrentTeam(): Team | null {
  const teams = useTeams();
  return teams.data?.[0] ?? null;
}

export interface Permissions {
  role: Role | null;
  isOwner: boolean;
  /** Members, the team, its integrations and the settings of its projects. */
  canManageTeam: boolean;
  /** Change or delete a task, a project or a skill with this creator. */
  canManageCreated: (createdBy: string | null | undefined) => boolean;
}

/** What the user can do in the current team. See ADR 0014. */
export function usePermissions(): Permissions {
  const { user } = useAuth();
  const role = useCurrentTeam()?.role ?? null;
  const canManageTeam = role === "owner" || role === "admin";
  return {
    role,
    isOwner: role === "owner",
    canManageTeam,
    canManageCreated: (createdBy) => canManageTeam || (!!createdBy && createdBy === user?.id),
  };
}

export function useMembers(teamId: string | undefined): UseQueryResult<Member[]> {
  return useQuery({
    queryKey: teamKeys.members(teamId ?? ""),
    queryFn: () => api.teams.members(teamId!),
    enabled: !!teamId,
  });
}

function useTeamMutation<T>(fn: (input: T) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => qc.invalidateQueries({ queryKey: teamKeys.teams }),
  });
}

export function useSetMemberRole(teamId: string) {
  return useTeamMutation(({ userId, role }: { userId: string; role: Role }) =>
    api.teams.setRole(teamId, userId, role),
  );
}

export function useRemoveMember(teamId: string) {
  return useTeamMutation((userId: string) => api.teams.removeMember(teamId, userId));
}

export function useLeaveTeam(teamId: string) {
  return useTeamMutation(() => api.teams.leave(teamId));
}

export function useUpdateTeam(teamId: string) {
  return useTeamMutation((input: { name?: string; slug?: string }) => api.teams.update(teamId, input));
}
