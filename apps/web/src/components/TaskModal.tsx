import { useEffect, useRef, useState } from "react";
import { Paperclip, Trash2, X } from "lucide-react";
import type {
  CreateTaskInput,
  Priority,
  ProjectState,
  Task,
  TaskStatus,
  UpdateTaskInput,
} from "@cotask/core";
import { Modal } from "./ui/Modal";
import { Button } from "./ui/Button";
import { FieldLabel, Input, Textarea } from "./ui/Field";
import {
  AgentAssigneePicker,
  AssigneePicker,
  CloseOnMergePicker,
  LabelsPicker,
  PriorityPicker,
  ProjectPicker,
  StatePicker,
  StatusPicker,
} from "./pickers";
import { LabelChip } from "./LabelChip";
import { FileKindIcon, formatSize } from "./room/RoomFiles";
import {
  useAgents,
  useCreateTask,
  useDeleteTask,
  useLabels,
  useProjects,
  useUpdateTask,
  useUsers,
} from "@/hooks/queries";
import {
  useProjectStates,
  useProjectWorkflows,
  useSkills,
  useUploadTaskFiles,
  useWorkflows,
} from "@/hooks/roomQueries";
import {
  hasHandlers,
  startsForNewTask,
  stateLineHint,
  triggersByState,
} from "@/lib/workflow";
import { usePermissions } from "@/hooks/teamQueries";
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
  assigneeAgentId: string | null;
  closeOnMerge: boolean | null;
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
    assigneeAgentId: null,
    closeOnMerge: null,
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
    assigneeAgentId: t.assigneeAgentId,
    closeOnMerge: t.closeOnMerge,
    estimate: t.estimate != null ? String(t.estimate) : "",
    dueDate: toDateInputValue(t.dueDate),
    labelIds: t.labels.map((l) => l.id),
  };
}

export function TaskModal({
  open,
  onClose,
  task,
  defaultStatus,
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
  const uploadFiles = useUploadTaskFiles();
  const { canManageCreated } = usePermissions();

  const [form, setForm] = useState<FormState>(
    emptyState(defaultStatus ?? "todo", defaultProjectId, defaultStateId),
  );
  // Whether the person, or the place the modal was opened from, chose the state.
  const [stateChosen, setStateChosen] = useState(false);
  // Whether the user explicitly changed the status/state inside the dialog.
  const [userPickedState, setUserPickedState] = useState(false);
  const states = useProjectStates(form.projectId);
  const enabled = useProjectWorkflows(form.projectId ?? undefined);
  const library = useWorkflows();
  const triggers = triggersByState(enabled.data ?? [], library.data ?? []);
  const agents = useAgents();
  const skills = useSkills();
  // A project with a handler in its state table does not use the library.
  const usesTable = hasHandlers(states.data ?? []);

  // A new issue of a project whose agents work on it starts in Backlog:
  // nothing runs until the person discusses it or moves it. Without agents
  // the default stays Todo.
  const hasWorkflow = usesTable || (enabled.data ?? []).length > 0;
  useEffect(() => {
    if (!open || isEdit || stateChosen) return;
    const status = form.projectId && hasWorkflow && !form.assigneeAgentId ? "backlog" : "todo";
    setForm((f) => (f.status === status && f.stateId === null ? f : { ...f, status, stateId: null }));
  }, [open, isEdit, stateChosen, form.projectId, hasWorkflow, form.assigneeAgentId]);
  const [error, setError] = useState<string | null>(null);
  // The files of a new issue wait until the issue exists.
  const [files, setFiles] = useState<File[]>([]);
  const fileInput = useRef<HTMLInputElement>(null);
  // Set when the issue exists but a file failed; a retry uploads only the rest.
  const [created, setCreated] = useState<Task | null>(null);

  useEffect(() => {
    if (!open) return;
    setError(null);
    setFiles([]);
    setCreated(null);
    setStateChosen(defaultStatus !== undefined || !!defaultStateId);
    setUserPickedState(false);
    setForm(
      task
        ? fromTask(task)
        : emptyState(defaultStatus ?? "todo", defaultProjectId, defaultStateId),
    );
  }, [open, task, defaultStatus, defaultProjectId, defaultStateId]);

  function patch<K extends keyof FormState>(key: K, value: FormState[K]) {
    setForm((f) => ({ ...f, [key]: value }));
  }

  function attach(list: FileList | null | undefined) {
    const picked = Array.from(list ?? []);
    if (picked.length > 0) setFiles((fs) => [...fs, ...picked]);
  }

  const submitting =
    createTask.isPending ||
    updateTask.isPending ||
    deleteTask.isPending ||
    uploadFiles.isPending;

  async function handleSubmit() {
    if (!form.title.trim()) {
      setError("Title is required");
      return;
    }
    setError(null);
    const estimate =
      form.estimate.trim() === "" ? null : Number(form.estimate.trim());
    const dueDate = fromDateInputValue(form.dueDate);

    let target = created;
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
          assigneeAgentId: form.assigneeAgentId,
          closeOnMerge: form.closeOnMerge,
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
          assigneeAgentId: form.assigneeAgentId,
          closeOnMerge: form.closeOnMerge,
          estimate: Number.isNaN(estimate as number) ? null : estimate,
          dueDate,
          labelIds: form.labelIds,
        };
        if (!target) {
          target = await createTask.mutateAsync(input);
          setCreated(target);
        }
        if (files.length > 0) {
          await uploadFiles.mutateAsync({
            taskId: target.id,
            files,
            onUploaded: (file) => setFiles((fs) => fs.filter((f) => f !== file)),
          });
        }
      }
      onClose();
    } catch (e) {
      const message = e instanceof Error ? e.message : "Something went wrong";
      setError(
        target
          ? `${target.identifier} is created, but a file failed to upload: ${message}. Try again to upload the remaining files.`
          : message,
      );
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
      fileHandlers={{
        onPaste: (e) => {
          // Pasted text stays with the field that has the focus.
          if (isEdit || e.clipboardData.files.length === 0) return;
          e.preventDefault();
          attach(e.clipboardData.files);
        },
        onDragOver: (e) => {
          if (isEdit || !e.dataTransfer.types.includes("Files")) return;
          e.preventDefault();
        },
        onDrop: (e) => {
          if (isEdit || !e.dataTransfer.types.includes("Files")) return;
          e.preventDefault();
          attach(e.dataTransfer.files);
        },
      }}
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
            {isEdit && canManageCreated(task?.createdBy) && (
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
              {isEdit ? "Save changes" : created ? "Upload files" : "Create issue"}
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
              onChange={(s) => {
                setStateChosen(true);
                setUserPickedState(true);
                setForm((f) => ({ ...f, stateId: s.id, status: s.category }));
              }}
            />
          ) : (
            <StatusPicker
              value={form.status}
              onChange={(s) => {
                setStateChosen(true);
                setUserPickedState(true);
                patch("status", s);
              }}
            />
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
          <AgentAssigneePicker
            value={form.assigneeAgentId}
            agents={agents.data ?? []}
            onChange={(id) => {
              setForm((f) => {
                if (!isEdit && id && !userPickedState && f.status === "backlog") {
                  return { ...f, assigneeAgentId: id, status: "todo", stateId: null };
                }
                return { ...f, assigneeAgentId: id };
              });
              if (!isEdit && id && !userPickedState && form.status === "backlog") {
                setStateChosen(true);
              }
            }}
          />
          <CloseOnMergePicker
            value={form.closeOnMerge}
            onChange={(next) => patch("closeOnMerge", next)}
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
          {!isEdit && (
            <>
              <input
                ref={fileInput}
                type="file"
                multiple
                hidden
                aria-label="Files to attach"
                onChange={(e) => {
                  attach(e.target.files);
                  // The same file can be chosen again.
                  e.target.value = "";
                }}
              />
              <button
                type="button"
                onClick={() => fileInput.current?.click()}
                title="Attach files, or paste or drop them in the form"
                aria-label="Attach files"
                className="inline-flex h-7 items-center gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 text-[13px] text-[var(--color-muted)] transition-colors hover:border-[var(--color-line-strong)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
              >
                <Paperclip size={13} />
              </button>
            </>
          )}
        </div>

        {files.length > 0 && (
          <ul aria-label="Files to upload" className="flex flex-wrap gap-1.5">
            {files.map((f, i) => (
              <li
                key={`${i}-${f.name}`}
                className="inline-flex max-w-full items-center gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 py-0.5 pl-2 pr-1 text-[11.5px]"
              >
                <FileKindIcon contentType={f.type} />
                <span className="max-w-[180px] truncate text-[var(--color-fg)]">{f.name}</span>
                <span className="shrink-0 text-[10.5px] text-[var(--color-faint)]">{formatSize(f.size)}</span>
                <button
                  type="button"
                  onClick={() => setFiles((fs) => fs.filter((x) => x !== f))}
                  disabled={uploadFiles.isPending}
                  aria-label={`Remove ${f.name}`}
                  title="Remove"
                  className="rounded-[var(--radius-sm)] p-0.5 text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring disabled:pointer-events-none disabled:opacity-40"
                >
                  <X size={11} />
                </button>
              </li>
            ))}
          </ul>
        )}

        {!isEdit && form.projectId && hasWorkflow && (
          <TriggerHint
            state={
              (states.data ?? []).find((s) => s.id === form.stateId) ??
              (states.data ?? []).find((s) => s.category === form.status) ??
              null
            }
            triggers={triggers}
            lineHint={
              usesTable ? (s) => stateLineHint(s, agents.data ?? [], skills.data ?? []) : undefined
            }
          />
        )}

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

/** Says what creating the issue in the chosen state starts, before it does. */
function TriggerHint({
  state,
  triggers,
  lineHint,
}: {
  state: ProjectState | null;
  triggers: ReturnType<typeof triggersByState>;
  /** Set for a project that uses the state table; it replaces the triggers. */
  lineHint?: (state: ProjectState) => string | null;
}) {
  if (!state) return null;
  if (lineHint) {
    const hint = lineHint(state);
    if (!hint) return null;
    return <p className="text-[12px] leading-relaxed text-[var(--color-faint)]">{hint}.</p>;
  }
  const w = triggers.get(state.name.toLowerCase());
  const starts = startsForNewTask(w);
  return (
    <p className="text-[12px] leading-relaxed text-[var(--color-faint)]">
      {starts && w ? (
        w.slug === "draft" ? (
          <>
            In {state.name} no agent starts by itself. Comment on the issue to discuss it with
            the dispatcher, or move it to Todo to start the build.
          </>
        ) : (
          <>
            Creating the issue in {state.name} starts{" "}
            <span className="font-mono text-[11.5px] text-[var(--color-muted)]">{w.slug}</span> at
            once.
          </>
        )
      ) : (
        <>No workflow starts in {state.name}.</>
      )}
    </p>
  );
}
