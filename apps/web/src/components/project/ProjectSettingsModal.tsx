import { useState, type ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { Archive, ArchiveRestore, ChevronRight, Hash, Trash2, Workflow as WorkflowIcon } from "lucide-react";
import type { Project } from "@cotask/core";
import { Modal } from "@/components/ui/Modal";
import { Button } from "@/components/ui/Button";
import { Input, Textarea } from "@/components/ui/Field";
import { ProjectColorPicker, ProjectIconPicker, ProjectTile } from "@/components/ProjectIcon";
import { useDeleteProject, useUpdateProject } from "@/hooks/queries";
import { useTeamPath } from "@/team/TeamScope";
import { cn } from "@/lib/cn";

/** A group of rows on a rounded panel, as in the settings of the phone app. */
function Group({ title, footer, children }: { title?: string; footer?: ReactNode; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-1.5">
      {title && (
        <h3 className="px-3 text-[11px] font-medium uppercase tracking-[0.04em] text-[var(--color-faint)]">{title}</h3>
      )}
      <div className="divide-y divide-[var(--color-hairline)] overflow-hidden rounded-[12px] border border-[var(--color-border)] bg-[var(--color-panel)]">
        {children}
      </div>
      {footer && <p className="px-3 text-[12px] text-[var(--color-faint)]">{footer}</p>}
    </section>
  );
}

/** The coloured square of a row, with a white symbol. */
function RowIcon({ color, children }: { color: string; children: ReactNode }) {
  return (
    <span
      aria-hidden
      className="flex h-6 w-6 shrink-0 items-center justify-center rounded-[6px] text-white"
      style={{ backgroundColor: color }}
    >
      {children}
    </span>
  );
}

const rowCls =
  "flex w-full items-center gap-3 px-3 py-2.5 text-left text-[13px] text-[var(--color-fg)] transition-colors focus-ring";

/**
 * The settings of a project, opened from the gear of its page: the name,
 * the summary, the icon and the colour, the workflow, and archive or delete.
 */
export function ProjectSettingsModal({ project, onClose }: { project: Project; onClose: () => void }) {
  const navigate = useNavigate();
  const path = useTeamPath();
  const update = useUpdateProject();
  const remove = useDeleteProject();
  const [name, setName] = useState(project.name);
  const [description, setDescription] = useState(project.description ?? "");
  const [color, setColor] = useState(project.color);
  const [icon, setIcon] = useState(project.icon ?? "");
  const [confirmingDelete, setConfirmingDelete] = useState(false);

  const archived = project.status === "archived";
  const changed =
    name.trim() !== project.name ||
    description !== (project.description ?? "") ||
    color !== project.color ||
    icon !== (project.icon ?? "");
  const busy = update.isPending || remove.isPending;
  const error = update.error ?? remove.error;

  function save() {
    update.mutate({ id: project.id, input: { name: name.trim(), description, color, icon } }, { onSuccess: onClose });
  }

  return (
    <Modal
      open
      onClose={onClose}
      width="max-w-lg"
      title="Project settings"
      footer={
        <>
          <Button variant="ghost" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" size="sm" disabled={!changed || !name.trim() || busy} onClick={save}>
            Save
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-5">
        <div className="flex flex-col items-center gap-1.5 pt-1">
          <ProjectTile project={{ color, icon }} size={56} />
          <div className="mt-1 max-w-full truncate text-[16px] font-semibold text-[var(--color-fg-strong)]">
            {name.trim() || project.name}
          </div>
          <div className="font-mono text-[11.5px] text-[var(--color-faint)]">
            {project.key}
            {archived ? " · Archived" : ""}
          </div>
        </div>

        <Group title="Name and summary">
          <div className="flex flex-col gap-2 p-3">
            <Input aria-label="Project name" value={name} onChange={(e) => setName(e.target.value)} placeholder="Project name" />
            <Textarea
              aria-label="Summary"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Add a short summary…"
              rows={3}
            />
          </div>
        </Group>

        <Group title="Icon and color">
          <div className="flex flex-col gap-3 p-3">
            <ProjectIconPicker value={icon} color={color} onChange={setIcon} />
            <ProjectColorPicker value={color} onChange={setColor} />
          </div>
        </Group>

        <Group footer={`Issues of this project are named ${project.key}-1, ${project.key}-2, and so on.`}>
          <div className={rowCls}>
            <RowIcon color="#8e8e93">
              <Hash size={14} strokeWidth={2.4} />
            </RowIcon>
            <span className="flex-1">Key</span>
            <span className="font-mono text-[12.5px] text-[var(--color-muted)]">{project.key}</span>
          </div>
          <button
            type="button"
            className={cn(rowCls, "hover:bg-[var(--color-elevated)]/60")}
            onClick={() => {
              onClose();
              navigate(path(`/projects/${project.id}/workflow`));
            }}
          >
            <RowIcon color="var(--color-accent)">
              <WorkflowIcon size={14} strokeWidth={2.4} />
            </RowIcon>
            <span className="flex-1">
              Workflow
              <span className="block text-[11.5px] text-[var(--color-faint)]">
                States, handlers, the owner, the bot and the repository
              </span>
            </span>
            <ChevronRight size={15} className="text-[var(--color-faint)]" />
          </button>
        </Group>

        <Group>
          <button
            type="button"
            disabled={busy}
            className={cn(rowCls, "hover:bg-[var(--color-elevated)]/60 disabled:opacity-50")}
            onClick={() =>
              update.mutate({ id: project.id, input: { status: archived ? "active" : "archived" } })
            }
          >
            <RowIcon color="#8e8e93">
              {archived ? <ArchiveRestore size={14} strokeWidth={2.4} /> : <Archive size={14} strokeWidth={2.4} />}
            </RowIcon>
            <span className="flex-1">{archived ? "Restore project" : "Archive project"}</span>
          </button>
          <button
            type="button"
            disabled={busy}
            className={cn(rowCls, "text-[var(--color-danger-fg)] hover:bg-[var(--color-elevated)]/60 disabled:opacity-50")}
            onClick={() => {
              if (!confirmingDelete) {
                setConfirmingDelete(true);
                return;
              }
              remove.mutate(project.id, {
                onSuccess: () => {
                  onClose();
                  navigate(path());
                },
              });
            }}
          >
            <RowIcon color="var(--color-danger)">
              <Trash2 size={14} strokeWidth={2.4} />
            </RowIcon>
            <span className="flex-1">
              {confirmingDelete ? "Click again to delete the project" : "Delete project"}
              {confirmingDelete && (
                <span className="block text-[11.5px] text-[var(--color-faint)]">
                  Its issues, schedules and channel are deleted too. This cannot be undone.
                </span>
              )}
            </span>
          </button>
        </Group>

        {error && <p className="text-[12px] text-[var(--color-danger-fg)]">{error.message}</p>}
      </div>
    </Modal>
  );
}
