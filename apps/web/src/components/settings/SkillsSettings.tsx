import { useState } from "react";
import { BookOpen, Plus } from "lucide-react";
import type { Skill } from "@cotask/core";
import { useSkills } from "@/hooks/roomQueries";
import { SkillModal } from "@/components/skills/SkillModal";
import { Button } from "@/components/ui/Button";
import { SectionHeader } from "@/components/settings/SettingsSection";

function SkillRow({ skill, onOpen }: { skill: Skill; onOpen: () => void }) {
  return (
    <button
      onClick={onOpen}
      className="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-[var(--color-elevated)]/60 focus-ring"
    >
      <BookOpen size={15} className="shrink-0 text-[var(--color-faint)]" />
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate text-[13px] font-medium text-[var(--color-fg)]">{skill.name}</span>
          {skill.builtin && (
            <span className="rounded-full border border-[var(--color-border)] px-1.5 py-px text-[10.5px] font-medium uppercase tracking-wide text-[var(--color-muted)]">
              built-in
            </span>
          )}
        </div>
        {skill.description && (
          <p className="mt-0.5 truncate text-[12.5px] text-[var(--color-muted)]">{skill.description}</p>
        )}
      </div>
    </button>
  );
}

/** The skills of the team, in Settings. */
export function SkillsSettings() {
  const skills = useSkills();
  // undefined: closed. null: create. An id: edit that skill.
  const [editing, setEditing] = useState<string | null | undefined>(undefined);
  const list = skills.data ?? [];
  const editingSkill = editing ? (list.find((s) => s.id === editing) ?? null) : null;

  return (
    <>
      <SectionHeader
        title="Skills"
        description="Instructions that an agent follows when it handles a state. You choose a skill for each state on the Workflow page of a project."
        action={
          <Button variant="primary" size="sm" onClick={() => setEditing(null)}>
            <Plus size={14} />
            New skill
          </Button>
        }
      />

        {skills.isLoading ? (
          <div className="flex h-40 items-center justify-center gap-2 text-[13px] text-[var(--color-faint)]">
            <span className="h-3.5 w-3.5 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
            Loading skills…
          </div>
        ) : skills.error ? (
          <p className="text-[12.5px] text-[var(--color-danger-fg)]">{skills.error.message}</p>
        ) : list.length === 0 ? (
          <p className="text-[12.5px] text-[var(--color-faint)]">There are no skills yet.</p>
        ) : (
          <div className="divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[var(--radius-lg)] border border-[var(--color-border)]">
            {list.map((s) => (
              <SkillRow key={s.id} skill={s} onOpen={() => setEditing(s.id)} />
            ))}
          </div>
        )}
      {editing !== undefined && (
        <SkillModal key={editing ?? "new"} open onClose={() => setEditing(undefined)} skill={editingSkill} />
      )}
    </>
  );
}
