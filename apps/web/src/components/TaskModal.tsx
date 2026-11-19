import { useEffect, useState } from "react";
import { Trash2 } from "lucide-react";
import type {
  CreateTaskInput,
  Priority,
  Task,
  TaskStatus,
  UpdateTaskInput,
} from "@cotask/core";
import { Modal } from "./ui/Modal";
import { Button } from "./ui/Button";
import { FieldLabel, Input, Textarea } from "./ui/Field";
import {
  AssigneePicker,
  LabelsPicker,
  PriorityPicker,
  ProjectPicker,
  StatePicker,
  StatusPicker,
} from "./pickers";
import { LabelChip } from "./LabelChip";
import {
  useCreateTask,
  useDeleteTask,
  useLabels,
  useProjects,
  useUpdateTask,
  useUsers,
} from "@/hooks/queries";
import { useProjectStates } from "@/hooks/roomQueries";
import { fromDateInputValue, toDateInputValue } from "@/lib/format";

interface TaskModalProps {
  open: boolean;
  onClose: () => void;
  /** When provided, the modal is in edit mode. */
  task?: Task | null;
  /** Defaults for create mode. */
  defaultStatus?: TaskStatus;
  defaultProjectId?: string | null;
  defaultStateId?: string | null;
}

interface FormState {
  title: string;
  description: string;
  status: TaskStatus;
  /** The state in the project; null lets the server choose one for status. */
  stateId: string | null;
  priority: Priority;
  projectId: string | null;
  assigneeId: string | null;
  estimate: string;
  dueDate: string;
  labelIds: string[];
}

function emptyState(
  defaultStatus: TaskStatus,
  defaultProjectId: string | null,
  defaultStateId: string | null,
): FormState {
  return {
    title: "",
    description: "",
    status: defaultStatus,
    stateId: defaultStateId,
    priority: 0,
    projectId: defaultProjectId,
    assigneeId: null,
    estimate: "",
    dueDate: "",
    labelIds: [],
  };
}

function fromTask(t: Task): FormState {
  return {
    title: t.title,
    description: t.description ?? "",
    status: t.status,
    stateId: t.stateId,
    priority: t.priority,
    projectId: t.projectId,
    assigneeId: t.assigneeId,
    estimate: t.estimate != null ? String(t.estimate) : "",
    dueDate: toDateInputValue(t.dueDate),
    labelIds: t.labels.map((l) => l.id),
  };
}

export function TaskModal({
  open,
  onClose,
  task,
  defaultStatus = "todo",
  defaultProjectId = null,
  defaultStateId = null,
}: TaskModalProps) {
  const isEdit = !!task;
  const projects = useProjects();
  const users = useUsers();
  const labelsQuery = useLabels();
  const createTask = useCreateTask();
  const updateTask = useUpdateTask();
  const deleteTask = useDeleteTask();

  const [form, setForm] = useState<FormState>(
    emptyState(defaultStatus, defaultProjectId, defaultStateId),
  );
  const states = useProjectStates(form.projectId);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setError(null);
    setForm(
      task ? fromTask(task) : emptyState(defaultStatus, defaultProjectId, defaultStateId),
    );
  }, [open, task, defaultStatus, defaultProjectId, defaultStateId]);

  function patch<K extends keyof FormState>(key: K, value: FormState[K]) {
    setForm((f) => ({ ...f, [key]: value }));
  }

  const submitting =
    createTask.isPending || updateTask.isPending || deleteTask.isPending;

  async function handleSubmit() {
    if (!form.title.trim()) {
      setError("Title is required");
      return;
    }
    setError(null);
    const estimate =
      form.estimate.trim() === "" ? null : Number(form.estimate.trim());
    const dueDate = fromDateInputValue(form.dueDate);

    try {
      if (isEdit && task) {
        const input: UpdateTaskInput = {
          title: form.title.trim(),
          description: form.description,
          status: form.status,
          stateId: form.stateId ?? undefined,
          priority: form.priority,
          projectId: form.projectId,
          assigneeId: form.assigneeId,
          estimate: Number.isNaN(estimate as number) ? null : estimate,
          dueDate,
          labelIds: form.labelIds,
        };
        await updateTask.mutateAsync({ id: task.id, input });
      } else {
        const input: CreateTaskInput = {
          title: form.title.trim(),
          description: form.description || undefined,
          status: form.status,
          stateId: form.stateId ?? undefined,
          priority: form.priority,
          projectId: form.projectId,
          assigneeId: form.assigneeId,
          estimate: Number.isNaN(estimate as number) ? null : estimate,
          dueDate,
          labelIds: form.labelIds,
        };
        await createTask.mutateAsync(input);
      }
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Something went wrong");
    }
  }

  async function handleDelete() {
    if (!task) return;
    try {
      await deleteTask.mutateAsync(task.id);
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to delete");
    }
  }

  const allLabels = labelsQuery.data ?? [];
  const selectedLabels = allLabels.filter((l) => form.labelIds.includes(l.id));

  return (
    <Modal
      open={open}
      onClose={onClose}
      width="max-w-2xl"
      title={
        <div className="flex items-center gap-2">
          {isEdit && task ? (
            <span className="font-mono text-xs text-[var(--color-muted)]">
              {task.identifier}
            </span>
          ) : (
            <span>New issue</span>
          )}
        </div>
      }
      footer={
        <div className="flex w-full items-center justify-between">
          <div>
            {isEdit && (
              <Button
                variant="danger"
                size="sm"
                onClick={handleDelete}
                disabled={submitting}
              >
                <Trash2 size={13} />
                Delete
              </Button>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button variant="ghost" onClick={onClose} disabled={submitting}>
              Cancel
            </Button>
            <Button variant="primary" onClick={handleSubmit} disabled={submitting}>
              {isEdit ? "Save changes" : "Create issue"}
            </Button>
          </div>
        </div>
      }
    >
      <div className="space-y-3">
        <input
          autoFocus
          value={form.title}
          onChange={(e) => patch("title", e.target.value)}
          placeholder="Issue title"
          className="w-full bg-transparent text-[17px] font-semibold tracking-tight text-[var(--color-fg-strong)] placeholder:font-normal placeholder:text-[var(--color-faint)] focus:outline-none"
        />
        <Textarea
          value={form.description}
          onChange={(e) => patch("description", e.target.value)}
          placeholder="Add description…"
          rows={4}
        />

        <div className="flex flex-wrap items-center gap-2 pt-1">
          {form.projectId && states.data && states.data.length > 0 ? (
            <StatePicker
              value={
                form.stateId ??
                states.data.find((s) => s.category === form.status)?.id ??
                null
              }
              states={states.data}
              onChange={(s) =>
                setForm((f) => ({ ...f, stateId: s.id, status: s.category }))
              }
            />
          ) : (
            <StatusPicker value={form.status} onChange={(s) => patch("status", s)} />
          )}
          <PriorityPicker
            value={form.priority}
            onChange={(p) => patch("priority", p)}
          />
          <ProjectPicker
            value={form.projectId}
            projects={projects.data ?? []}
            // The states belong to the project, so a new project clears it.
            onChange={(id) => setForm((f) => ({ ...f, projectId: id, stateId: null }))}
          />
          <AssigneePicker
            value={form.assigneeId}
            users={users.data ?? []}
            onChange={(id) => patch("assigneeId", id)}
          />
          <LabelsPicker
            value={form.labelIds}
            labels={allLabels}
            onToggle={(id) =>
              patch(
                "labelIds",
                form.labelIds.includes(id)
                  ? form.labelIds.filter((x) => x !== id)
                  : [...form.labelIds, id],
              )
            }
          />
        </div>

        {selectedLabels.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {selectedLabels.map((l) => (
              <LabelChip key={l.id} label={l} />
            ))}
          </div>
        )}

        <div className="grid grid-cols-2 gap-3 pt-1">
          <div>
            <FieldLabel>Due date</FieldLabel>
            <Input
              type="date"
              value={form.dueDate}
              onChange={(e) => patch("dueDate", e.target.value)}
            />
          </div>
          <div>
            <FieldLabel>Estimate (points)</FieldLabel>
            <Input
              type="number"
              min={0}
              value={form.estimate}
              onChange={(e) => patch("estimate", e.target.value)}
              placeholder="—"
            />
          </div>
        </div>

        {error && (
          <div className="rounded-[var(--radius-md)] border border-[color-mix(in_srgb,var(--color-danger)_40%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_12%,transparent)] px-3 py-2 text-[13px] text-[var(--color-danger-fg)]">
            {error}
          </div>
        )}
      </div>
    </Modal>
  );
}
