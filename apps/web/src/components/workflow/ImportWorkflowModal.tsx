import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, type WorkflowIssue } from "@cotask/core";
import { api } from "@/lib/api";
import { roomKeys } from "@/hooks/roomQueries";
import { Modal } from "@/components/ui/Modal";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";

const EXAMPLE = `name: hotfix
description: A fixer builds the task and hands it to review
on:
  states: [Hotfix]
roles:
  fixer:
    max_attempts: 2
steps:
  - id: fix
    launch: fixer
    prompt: Fix \${{ task.identifier }}. \${{ task.description }}
    resume_prompt: Continue the fix of \${{ task.identifier }}.
    expect:
      delivery: handoff
      verdicts: [done, blocked]
  - if: steps.fix.outcome == 'done'
    transition:
      state: In Review
`;

function issuesOf(err: unknown): WorkflowIssue[] | null {
  if (err instanceof ApiError && err.status === 422) {
    const body = err.body as { issues?: WorkflowIssue[] } | null;
    return body?.issues ?? null;
  }
  return null;
}

/**
 * Adds a workflow to the library from YAML. The server validates it; an
 * invalid workflow is not saved and its issues are listed.
 */
export function ImportWorkflowModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const qc = useQueryClient();
  const [slug, setSlug] = useState("");
  const [yaml, setYaml] = useState("");
  const save = useMutation({
    mutationFn: () => api.workflows.create({ slug: slug.trim(), yaml }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: roomKeys.workflows });
      setSlug("");
      setYaml("");
      onClose();
    },
  });

  const issues = issuesOf(save.error);

  return (
    <Modal
      open={open}
      onClose={onClose}
      width="max-w-2xl"
      title="New workflow from YAML"
      footer={
        <div className="flex w-full items-center justify-end gap-2">
          <Button variant="ghost" onClick={onClose} disabled={save.isPending}>
            Cancel
          </Button>
          <Button
            variant="primary"
            onClick={() => save.mutate()}
            disabled={save.isPending || !slug.trim() || !yaml.trim()}
          >
            Save workflow
          </Button>
        </div>
      }
    >
      <div className="space-y-3">
        <div>
          <FieldLabel>Slug</FieldLabel>
          <Input value={slug} onChange={(e) => setSlug(e.target.value)} placeholder="hotfix" />
        </div>
        <div>
          <FieldLabel>Definition</FieldLabel>
          <Textarea
            value={yaml}
            onChange={(e) => setYaml(e.target.value)}
            rows={16}
            placeholder={EXAMPLE}
            className="font-mono text-[12px]"
            spellCheck={false}
          />
          <p className="mt-1 text-[11.5px] text-[var(--color-faint)]">
            Write prompts inline. A saved workflow gets a new version each time its definition changes.
          </p>
        </div>
        {issues ? (
          <ul className="space-y-1 rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_10%,transparent)] px-3 py-2 text-[12.5px] text-[var(--color-danger-fg)]">
            {issues.map((issue, i) => (
              <li key={i}>
                <span className="font-mono text-[11.5px]">{issue.code}</span>
                {issue.stepId ? ` (step ${issue.stepId})` : ""}: {issue.message}
              </li>
            ))}
          </ul>
        ) : (
          save.error && (
            <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
              {save.error.message}
            </div>
          )
        )}
      </div>
    </Modal>
  );
}
