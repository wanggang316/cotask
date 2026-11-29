import { ChevronsUpDown, Plus } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { Dropdown, DropdownItem } from "./ui/Dropdown";
import { NEW_TEAM_PATH, resetTeamSelections, teamPath, useTeam, useTeams } from "@/team/TeamScope";
import { cn } from "@/lib/cn";

/** The initial of a team, as its mark in the switcher. */
function TeamMark({ name }: { name: string }) {
  return (
    <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-[var(--radius-sm)] bg-[color-mix(in_srgb,var(--color-accent)_22%,transparent)] text-[11px] font-semibold uppercase text-[var(--color-fg-strong)]">
      {name.trim().charAt(0) || "?"}
    </span>
  );
}

/** Lists the teams of the user, changes the team of the pages, and creates a team. */
export function TeamSwitcher() {
  const team = useTeam();
  const teams = useTeams();
  const navigate = useNavigate();

  return (
    <Dropdown
      role="menu"
      className="px-2.5 pb-2"
      contentClassName="inset-x-2.5 min-w-0"
      trigger={(open) => (
        <button
          type="button"
          aria-label="Switch team"
          aria-haspopup="menu"
          aria-expanded={open}
          className={cn(
            "flex w-full items-center gap-2 rounded-[var(--radius-md)] px-2 py-1.5 text-left text-[13px] transition-colors focus-ring",
            open ? "bg-[var(--color-elevated)]" : "hover:bg-[var(--color-elevated)]/60",
          )}
        >
          <TeamMark name={team.name} />
          <span className="min-w-0 flex-1 truncate font-medium text-[var(--color-fg)]">{team.name}</span>
          <ChevronsUpDown size={13} className="shrink-0 text-[var(--color-faint)]" />
        </button>
      )}
    >
      {(close) => (
        <>
          <div className="px-2 pb-1 pt-1.5 text-[10.5px] font-semibold uppercase tracking-[0.07em] text-[var(--color-faint)]">
            Teams
          </div>
          {(teams.data ?? []).map((t) => (
            <DropdownItem
              key={t.id}
              role="menuitem"
              selected={t.id === team.id}
              onClick={() => {
                close();
                if (t.id === team.id) return;
                resetTeamSelections();
                navigate(teamPath(t.slug));
              }}
            >
              <span className="flex items-center gap-2">
                <TeamMark name={t.name} />
                <span className="truncate">{t.name}</span>
              </span>
            </DropdownItem>
          ))}
          <div className="my-1 h-px bg-[var(--color-hairline)]" />
          <DropdownItem
            role="menuitem"
            onClick={() => {
              close();
              navigate(NEW_TEAM_PATH);
            }}
          >
            <span className="flex items-center gap-2">
              <Plus size={14} className="text-[var(--color-faint)]" />
              Create team
            </span>
          </DropdownItem>
        </>
      )}
    </Dropdown>
  );
}
