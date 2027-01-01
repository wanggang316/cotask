import { useEffect, useRef, useState } from "react";
import type { ProjectState, Task } from "@cotask/core";
import {
  AgentAssigneePicker,
  AssigneePicker,
  CloseOnMergePicker,
  LabelsPicker,
  PriorityPicker,
  StatePicker,
  StatusPicker,
} from "@/components/pickers";
import { LabelChip } from "@/components/LabelChip";
import { Markdown } from "@/components/chat/Markdown";
import { Button } from "@/components/ui/Button";
import { useAgents, useLabels, useUpdateTask, useUsers } from "@/hooks/queries";

/**
 * The fields of an issue at the top of its detail: the title and the
 * description, edited in place, and the properties, each a picker that saves
 * at once. Due date, estimate, project and delete stay in the edit form.
 */
export function IssueFields({
  task,
  states,
  onMove,
}: {
  task: Task;
  states: ProjectState[];
  /** Moves the issue to a state of its project. */
  onMove: (state: ProjectState) => void;
}) {
  const update = useUpdateTask();
  const users = useUsers();
  const agents = useAgents();
  const labels = useLabels();
  const allLabels = labels.data ?? [];
  const selected = allLabels.filter((l) => task.labels.some((x) => x.id === l.id));

  function save(input: Parameters<typeof update.mutate>[0]["input"]) {
    update.mutate({ id: task.id, input });
  }

  return (
    <div className="flex flex-col gap-2.5">
      <EditableTitle key={`t-${task.id}`} value={task.title} onSave={(title) => save({ title })} />
      <div aria-label="Properties" role="group" className="flex flex-wrap items-center gap-1.5">
        {task.projectId && states.length > 0 ? (
          <StatePicker value={task.stateId} states={states} onChange={onMove} />
        ) : (
          <StatusPicker value={task.status} onChange={(status) => save({ status })} />
        )}
        <PriorityPicker value={task.priority} onChange={(priority) => save({ priority })} />
        <AssigneePicker
          value={task.assigneeId}
          users={users.data ?? []}
          onChange={(assigneeId) => save({ assigneeId })}
        />
        <AgentAssigneePicker
          value={task.assigneeAgentId}
          agents={agents.data ?? []}
          onChange={(assigneeAgentId) => save({ assigneeAgentId })}
        />
        <CloseOnMergePicker
          value={task.closeOnMerge}
          onChange={(closeOnMerge) => save({ closeOnMerge })}
        />
        <LabelsPicker
          value={task.labels.map((l) => l.id)}
          labels={allLabels}
          onToggle={(id) => {
            const ids = task.labels.map((l) => l.id);
            save({ labelIds: ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id] });
          }}
        />
      </div>
      {selected.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {selected.map((l) => (
            <LabelChip key={l.id} label={l} />
          ))}
        </div>
      )}
      <EditableDescription
        key={`d-${task.id}`}
        value={task.description ?? ""}
        onSave={(description) => save({ description })}
      />
      {update.error && (
        <p className="text-[12px] text-[var(--color-danger-fg)]">{update.error.message}</p>
      )}
    </div>
  );
}

/** The title: a click edits it; Enter or leaving the field saves it, Escape cancels. */
function EditableTitle({ value, onSave }: { value: string; onSave: (title: string) => void }) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(value);
  const ref = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (!editing) setDraft(value);
  }, [value, editing]);

  useEffect(() => {
    const el = ref.current;
    if (!editing || !el) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [editing, draft]);

  function commit() {
    const title = draft.trim();
    setEditing(false);
    if (title && title !== value) onSave(title);
    else setDraft(value);
  }

  if (editing) {
    return (
      <textarea
        ref={ref}
        autoFocus
        rows={1}
        value={draft}
        aria-label="Title"
        onChange={(e) => setDraft(e.target.value.replace(/\n/g, " "))}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            commit();
          } else if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            setDraft(value);
            setEditing(false);
          }
        }}
        className="-mx-1.5 resize-none overflow-hidden rounded-[var(--radius-sm)] bg-transparent px-1.5 text-[17px] font-semibold leading-snug tracking-tight text-[var(--color-fg-strong)] outline-none ring-1 ring-[var(--color-accent)]"
      />
    );
  }
  return (
    <h2 className="text-[17px] font-semibold leading-snug tracking-tight text-[var(--color-fg-strong)]">
      <button
        type="button"
        onClick={() => setEditing(true)}
        title="Edit the title"
        className="-mx-1.5 w-[calc(100%+12px)] rounded-[var(--radius-sm)] px-1.5 text-left [overflow-wrap:anywhere] transition-colors hover:bg-[var(--color-elevated)]/60 focus-ring"
      >
        {value}
      </button>
    </h2>
  );
}

/**
 * The description, in Markdown. A click on it, or on "Add a description",
 * edits it. ⌘/Ctrl+Enter saves, Escape cancels.
 */
function EditableDescription({ value, onSave }: { value: string; onSave: (description: string) => void }) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(value);

  useEffect(() => {
    if (!editing) setDraft(value);
  }, [value, editing]);

  function commit() {
    setEditing(false);
    if (draft !== value) onSave(draft);
  }

  function cancel() {
    setDraft(value);
    setEditing(false);
  }

  if (editing) {
    return (
      <div className="flex flex-col gap-1.5">
        <textarea
          autoFocus
          value={draft}
          aria-label="Description"
          placeholder="Add a description…"
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
              e.preventDefault();
              commit();
            } else if (e.key === "Escape") {
              e.preventDefault();
              e.stopPropagation();
              cancel();
            }
          }}
          rows={Math.min(14, Math.max(4, draft.split("\n").length + 1))}
          className="w-full resize-y rounded-[var(--radius-md)] border border-[var(--color-accent)] bg-[var(--color-panel)] px-2.5 py-2 text-[13px] leading-relaxed text-[var(--color-fg)] outline-none placeholder:text-[var(--color-faint)]"
        />
        <div className="flex justify-end gap-1.5">
          <Button variant="ghost" size="sm" onClick={cancel}>
            Cancel
          </Button>
          <Button variant="primary" size="sm" onClick={commit}>
            Save
          </Button>
        </div>
      </div>
    );
  }
  if (!value.trim()) {
    return (
      <button
        type="button"
        onClick={() => setEditing(true)}
        className="self-start rounded-[var(--radius-sm)] text-[13px] text-[var(--color-faint)] transition-colors hover:text-[var(--color-muted)] focus-ring"
      >
        Add a description…
      </button>
    );
  }
  return (
    <div
      role="button"
      tabIndex={0}
      aria-label="Edit the description"
      title="Edit the description"
      onClick={(e) => {
        // A link in the description opens the link, not the editor.
        if ((e.target as HTMLElement).closest("a, button, img, video")) return;
        if (window.getSelection()?.toString()) return;
        setEditing(true);
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter" && e.target === e.currentTarget) {
          e.preventDefault();
          setEditing(true);
        }
      }}
      className="-mx-1.5 cursor-text rounded-[var(--radius-sm)] px-1.5 py-0.5 transition-colors hover:bg-[var(--color-elevated)]/50 focus-ring"
    >
      <Markdown content={value} />
    </div>
  );
}
