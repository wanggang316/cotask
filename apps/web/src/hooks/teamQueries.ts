import { useMutation, useQuery, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import type { JoinLink, JoinLinkRole, Member, TeamRole } from "@cotask/core";
import { api } from "@/lib/api";
import { useAuth } from "@/auth/AuthContext";
import { invalidateTeams, putTeam, useTeam } from "@/team/TeamScope";

export interface Permissions {
  role: TeamRole | null;
  isOwner: boolean;
  /** Members, the team, its integrations and the settings of its projects. */
  canManageTeam: boolean;
  /** Change or delete a task, a project or a skill with this creator. */
  canManageCreated: (createdBy: string | null | undefined) => boolean;
}

/** What the user can do in the team of the page. See ADR 0014. */
export function usePermissions(): Permissions {
  const { user } = useAuth();
  const role = useTeam().role ?? null;
  const canManageTeam = role === "owner" || role === "admin";
  return {
    role,
    isOwner: role === "owner",
    canManageTeam,
    canManageCreated: (createdBy) => canManageTeam || (!!createdBy && createdBy === user?.id),
  };
}

const membersKey = (teamId: string) => ["members", teamId] as const;

export function useMembers(): UseQueryResult<Member[]> {
  const { id } = useTeam();
  return useQuery({ queryKey: membersKey(id), queryFn: () => api.teams.members(id) });
}

/** A change of the team or its members. The list of teams holds the role of the user. */
function useTeamMutation<T, R>(fn: (teamId: string, input: T) => Promise<R>) {
  const qc = useQueryClient();
  const { id } = useTeam();
  return useMutation({
    mutationFn: (input: T) => fn(id, input),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: membersKey(id) });
      void invalidateTeams();
    },
  });
}

export function useSetMemberRole() {
  return useTeamMutation((teamId, { userId, role }: { userId: string; role: TeamRole }) =>
    api.teams.setRole(teamId, userId, role),
  );
}

export function useRemoveMember() {
  return useTeamMutation((teamId, userId: string) => api.teams.removeMember(teamId, userId));
}

export function useLeaveTeam() {
  return useMutation({ mutationFn: (teamId: string) => api.teams.leave(teamId) });
}

/**
 * Changes the name or the slug of the team. The list of teams gets the new
 * slug at once; the team scope then moves the pages to it.
 */
export function useUpdateTeam() {
  const { id } = useTeam();
  return useMutation({
    mutationFn: (input: { name?: string; slug?: string }) => api.teams.update(id, input),
    onSuccess: (team) => {
      putTeam(team);
      void invalidateTeams();
    },
  });
}

const joinLinksKey = (teamId: string) => ["join-links", teamId] as const;

/** The join links of the team; only an owner or an admin can list them. */
export function useJoinLinks(enabled: boolean): UseQueryResult<JoinLink[]> {
  const { id } = useTeam();
  return useQuery({ queryKey: joinLinksKey(id), queryFn: () => api.teams.joinLinks(id), enabled });
}

function useJoinLinkMutation<T, R>(fn: (teamId: string, input: T) => Promise<R>) {
  const qc = useQueryClient();
  const { id } = useTeam();
  return useMutation({
    mutationFn: (input: T) => fn(id, input),
    onSuccess: () => void qc.invalidateQueries({ queryKey: joinLinksKey(id) }),
  });
}

export function useCreateJoinLink() {
  return useJoinLinkMutation(
    (teamId, input: { role: JoinLinkRole; expiresAt?: string; maxUses?: number }) =>
      api.teams.createJoinLink(teamId, input),
  );
}

export function useDisableJoinLink() {
  return useJoinLinkMutation((teamId, linkId: string) => api.teams.disableJoinLink(teamId, linkId));
}
