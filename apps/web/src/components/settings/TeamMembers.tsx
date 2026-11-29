import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { LogOut, Trash2 } from "lucide-react";
import type { Member, TeamRole } from "@cotask/core";
import { useAuth } from "@/auth/AuthContext";
import { invalidateTeams, teamPath, useTeam } from "@/team/TeamScope";
import {
  useLeaveTeam,
  useMembers,
  usePermissions,
  useRemoveMember,
  useSetMemberRole,
  useUpdateTeam,
} from "@/hooks/teamQueries";
import { Avatar } from "@/components/Avatar";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input } from "@/components/ui/Field";

const selectClass =
  "h-7 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[12.5px] text-[var(--color-fg)] outline-none transition-[border-color] focus:border-[var(--color-accent)] disabled:opacity-60";

const ROLE_LABELS: Record<TeamRole, string> = { owner: "Owner", admin: "Admin", member: "Member" };

/** The roles that the user can give to the member; empty when none. */
function rolesFor(actor: TeamRole | null, target: Member): TeamRole[] {
  if (actor === "owner") return ["owner", "admin", "member"];
  if (actor === "admin" && target.role !== "owner") return ["admin", "member"];
  return [];
}

function TeamName() {
  const team = useTeam();
  const navigate = useNavigate();
  const { canManageTeam } = usePermissions();
  const update = useUpdateTeam();
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  useEffect(() => {
    setName(team.name);
    setSlug(team.slug);
  }, [team.name, team.slug]);
  const dirty = name.trim() !== team.name || slug.trim() !== team.slug;

  return (
    <form
      className="grid max-w-md grid-cols-2 gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        update.mutate(
          { name: name.trim(), slug: slug.trim() },
          // The pages of the team are under its slug.
          { onSuccess: (t) => navigate(teamPath(t.slug, "/settings") + "?tab=members", { replace: true }) },
        );
      }}
    >
      <div>
        <FieldLabel>Team name</FieldLabel>
        <Input value={name} onChange={(e) => setName(e.target.value)} disabled={!canManageTeam} />
      </div>
      <div>
        <FieldLabel>Slug</FieldLabel>
        <Input value={slug} onChange={(e) => setSlug(e.target.value)} disabled={!canManageTeam} />
      </div>
      {canManageTeam && (
        <div className="col-span-2 flex items-center gap-3">
          <Button type="submit" variant="secondary" size="sm" disabled={!dirty || update.isPending}>
            {update.isPending ? "Saving…" : "Save"}
          </Button>
          {update.error && (
            <span className="text-[12px] text-[var(--color-danger-fg)]">{update.error.message}</span>
          )}
        </div>
      )}
    </form>
  );
}

function MemberRow({ member }: { member: Member }) {
  const { user } = useAuth();
  const { role } = usePermissions();
  const setRole = useSetMemberRole();
  const remove = useRemoveMember();
  const [confirming, setConfirming] = useState(false);
  const isMe = member.userId === user?.id;
  const options = rolesFor(role, member);
  // A member removes itself with "Leave the team".
  const canRemove = !isMe && options.length > 0;
  const error = setRole.error ?? remove.error;

  return (
    <div className="px-4 py-3" data-testid={`member-${member.email}`}>
      <div className="flex items-center gap-3">
        <Avatar name={member.name || member.email} id={member.userId} size={28} />
        <div className="min-w-0 flex-1">
          <div className="truncate text-[13px] font-medium text-[var(--color-fg)]">
            {member.name || member.email}
            {isMe && <span className="ml-1.5 text-[12px] font-normal text-[var(--color-faint)]">(you)</span>}
          </div>
          <div className="truncate text-[12px] text-[var(--color-muted)]">{member.email}</div>
        </div>
        {options.length > 0 ? (
          <select
            aria-label={`Role of ${member.email}`}
            className={selectClass}
            value={member.role}
            disabled={setRole.isPending}
            onChange={(e) => setRole.mutate({ userId: member.userId, role: e.target.value as TeamRole })}
          >
            {options.map((r) => (
              <option key={r} value={r}>
                {ROLE_LABELS[r]}
              </option>
            ))}
          </select>
        ) : (
          <span className="text-[12.5px] text-[var(--color-muted)]">{ROLE_LABELS[member.role]}</span>
        )}
        {canRemove &&
          (confirming ? (
            <div className="flex items-center gap-1.5">
              <Button variant="ghost" size="sm" onClick={() => setConfirming(false)}>
                Cancel
              </Button>
              <Button
                variant="danger"
                size="sm"
                disabled={remove.isPending}
                onClick={() => remove.mutate(member.userId, { onSettled: () => setConfirming(false) })}
              >
                Remove
              </Button>
            </div>
          ) : (
            <Button
              variant="ghost"
              size="sm"
              aria-label={`Remove ${member.email}`}
              onClick={() => setConfirming(true)}
            >
              <Trash2 size={13} />
            </Button>
          ))}
      </div>
      {error && <p className="mt-1.5 text-[12px] text-[var(--color-danger-fg)]">{error.message}</p>}
    </div>
  );
}

function LeaveTeam() {
  const team = useTeam();
  const navigate = useNavigate();
  const leave = useLeaveTeam();
  const [confirming, setConfirming] = useState(false);

  return (
    <div className="max-w-xl rounded-[var(--radius-xl)] border border-[var(--color-border)] p-4">
      <div className="flex items-center justify-between gap-4">
        <div>
          <div className="text-[13px] font-medium text-[var(--color-fg)]">Leave the team</div>
          <div className="mt-0.5 text-[12px] leading-relaxed text-[var(--color-muted)]">
            Your agents stop working for {team.name}. Your tasks stay assigned to you. The last owner
            cannot leave.
          </div>
        </div>
        {confirming ? (
          <div className="flex shrink-0 items-center gap-2">
            <Button variant="ghost" size="sm" onClick={() => setConfirming(false)}>
              Cancel
            </Button>
            <Button
              variant="danger"
              size="sm"
              disabled={leave.isPending}
              onClick={() =>
                leave.mutate(team.id, {
                  // "/" goes to another team of the user, or to the page that creates one.
                  onSuccess: async () => {
                    await invalidateTeams();
                    navigate("/", { replace: true });
                  },
                })
              }
            >
              Leave
            </Button>
          </div>
        ) : (
          <Button variant="secondary" size="sm" className="shrink-0" onClick={() => setConfirming(true)}>
            <LogOut size={13} /> Leave
          </Button>
        )}
      </div>
      {leave.error && <p className="mt-2 text-[12px] text-[var(--color-danger-fg)]">{leave.error.message}</p>}
    </div>
  );
}

/** Settings → Members: the team, its members with their roles, and leaving. */
export function TeamMembers() {
  const members = useMembers();

  return (
    <div className="space-y-6">
      <TeamName />
      <div className="panel-raised divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-xl)] border border-[var(--color-border)]">
        {(members.data ?? []).map((m) => (
          <MemberRow key={m.userId} member={m} />
        ))}
      </div>
      <LeaveTeam />
    </div>
  );
}
