import { useEffect, useState } from "react";
import { ApiError, type Workflow, type WorkflowDefinition, type WorkflowIssue } from "@cotask/core";
import { Modal } from "@/components/ui/Modal";
import { Button } from "@/components/ui/Button";
import { Textarea } from "@/components/ui/Field";
import { useSaveDefinition } from "@/hooks/roomQueries";

function issuesOf(err: unknown): WorkflowIssue[] | null {
  if (err instanceof ApiError && err.status === 422) {
    const body = err.body as { issues?: WorkflowIssue[] } | null;
    return body?.issues ?? null;
  }
  return null;
}

/**
 * Edits the definition of a workflow as JSON. A save makes a new version;
 * runs that are active keep the version they started with.
 */
export function DefinitionModal({
  workflow,
  onClose,
}: {
  workflow: Workflow | null;
  onClose: () => void;
}) {
  const save = useSaveDefinition();
  const [text, setText] = useState("");
  const [parseError, setParseError] = useState<string | null>(null);

  const id = workflow?.id ?? null;
  useEffect(() => {
    if (!workflow) return;
    setText(JSON.stringify(workflow.definition, null, 2));
    setParseError(null);
    save.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  function submit() {
    if (!workflow) return;
    let definition: WorkflowDefinition;
    try {
      definition = JSON.parse(text) as WorkflowDefinition;
    } catch (e) {
      setParseError(e instanceof Error ? e.message : "The text is not valid JSON");
      return;
    }
    setParseError(null);
    save.mutate({ id: workflow.id, definition }, { onSuccess: onClose });
  }

  const issues = issuesOf(save.error);

  return (
    <Modal
      open={!!workflow}
      onClose={onClose}
      width="max-w-3xl"
      title={workflow ? `Definition of ${workflow.slug}` : ""}
      footer={
        <div className="flex w-full items-center justify-end gap-2">
          <Button variant="ghost" onClick={onClose} disabled={save.isPending}>
            Cancel
          </Button>
          <Button variant="primary" onClick={submit} disabled={save.isPending}>
            Save as version {(workflow?.version ?? 0) + 1}
          </Button>
        </div>
      }
    >
      <div className="space-y-3">
        <p className="text-[12.5px] leading-relaxed text-[var(--color-muted)]">
          Every project that enables this workflow uses the new version for its next run. A run
          that is active keeps the version it started with.
        </p>
        <Textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          rows={22}
          aria-label="Definition as JSON"
          className="font-mono text-[12px] leading-relaxed"
          spellCheck={false}
        />
        {parseError && <p className="text-[12.5px] text-[var(--color-danger-fg)]">{parseError}</p>}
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
          save.error && <p className="text-[12.5px] text-[var(--color-danger-fg)]">{save.error.message}</p>
        )}
      </div>
    </Modal>
  );
}
