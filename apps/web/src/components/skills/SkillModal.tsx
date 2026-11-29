import { useState } from "react";
import { Trash2 } from "lucide-react";
import { OWNER_SKILL_SLUG, type Skill } from "@cotask/core";
import { Modal } from "@/components/ui/Modal";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";
import { usePermissions } from "@/hooks/teamQueries";
import { useCreateSkill, useDeleteSkill, useUpdateSkill } from "@/hooks/roomQueries";

interface Form {
  name: string;
  description: string;
  content: string;
}

function formOf(skill: Skill | null): Form {
  return {
    name: skill?.name ?? "",
    description: skill?.description ?? "",
    content: skill?.content ?? "",
  };
}

/**
 * Creates a skill, or edits one: its name, its description and its text.
 * The form starts from the skill when the modal mounts, so the page gives the
 * modal a new key each time it opens. A reset after the first render would
 * remove what the person typed in that moment.
 */
export function SkillModal({
  open,
  onClose,
  skill,
}: {
  open: boolean;
  onClose: () => void;
  /** Null creates a skill. */
  skill: Skill | null;
}) {
  const [form, setForm] = useState<Form>(formOf(skill));
  const createSkill = useCreateSkill();
  const updateSkill = useUpdateSkill();
  const deleteSkill = useDeleteSkill();
  // A member changes only the skills that the member created.
  const { canManageCreated } = usePermissions();
  const readOnly = !!skill && !canManageCreated(skill.createdBy);

  function patch<K extends keyof Form>(key: K, value: Form[K]) {
    setForm((f) => ({ ...f, [key]: value }));
  }

  const busy = createSkill.isPending || updateSkill.isPending || deleteSkill.isPending;
  const error = createSkill.error ?? updateSkill.error ?? deleteSkill.error;

  function save() {
    const input = { name: form.name.trim(), description: form.description, content: form.content };
    if (skill) updateSkill.mutate({ id: skill.id, input }, { onSuccess: onClose });
    else createSkill.mutate(input, { onSuccess: onClose });
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      width="max-w-3xl"
      title={skill ? skill.name : "New skill"}
      footer={
        <div className="flex w-full items-center justify-between">
          <div>
            {skill && !skill.builtin && !readOnly && (
              <Button
                variant="danger"
                size="sm"
                disabled={busy}
                onClick={() => deleteSkill.mutate(skill.id, { onSuccess: onClose })}
              >
                <Trash2 size={13} />
                Delete
              </Button>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button variant="ghost" onClick={onClose} disabled={busy}>
              Cancel
            </Button>
            {!readOnly && (
              <Button variant="primary" onClick={save} disabled={busy || !form.name.trim()}>
                {skill ? "Save changes" : "Create skill"}
              </Button>
            )}
          </div>
        </div>
      }
    >
      <fieldset disabled={readOnly} className="m-0 min-w-0 space-y-3 border-0 p-0">
        {readOnly && (
          <p className="text-[12.5px] leading-relaxed text-[var(--color-muted)]">
            Only its creator, an owner or an admin of the team changes this skill.
          </p>
        )}
        {skill?.slug === OWNER_SKILL_SLUG && (
          <p className="text-[12.5px] leading-relaxed text-[var(--color-muted)]">
            The owner follows this skill in every task. It is not a skill for a state.
          </p>
        )}
        <div>
          <FieldLabel>Name</FieldLabel>
          <Input
            autoFocus={!skill}
            value={form.name}
            onChange={(e) => patch("name", e.target.value)}
            placeholder="Implement"
          />
        </div>
        <div>
          <FieldLabel>Description</FieldLabel>
          <Input
            value={form.description}
            onChange={(e) => patch("description", e.target.value)}
            placeholder="What an agent does with this skill"
          />
        </div>
        <div>
          <FieldLabel>Instructions in Markdown</FieldLabel>
          <Textarea
            value={form.content}
            onChange={(e) => patch("content", e.target.value)}
            rows={18}
            aria-label="Instructions"
            className="font-mono text-[12px] leading-relaxed"
            spellCheck={false}
          />
        </div>
        {error && (
          <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
            {error.message}
          </div>
        )}
      </fieldset>
    </Modal>
  );
}
