import { useState } from "react";
import { Archive, ArchiveRestore, ArrowUpRight, Trash2 } from "lucide-react";
import type { Project } from "@cotask/core";
import { Link, useNavigate } from "react-router-dom";
import { Modal } from "@/components/ui/Modal";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";
import { ProjectColorPicker, ProjectIcon, ProjectIconPicker } from "@/components/ProjectIcon";
import { useDeleteProject, useUpdateProject } from "@/hooks/queries";
import { useTeamPath } from "@/team/TeamScope";

/**
 * The settings of a project, opened from the gear of its page, laid out like
 * the other forms of the web app: the name, the description, the colour and
 * the icon; a link to the workflow; and archive or delete at the bottom.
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
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (changed && name.trim() && !busy) save();
        }}
      >
        <div className="grid grid-cols-[1fr_auto] gap-3">
          <div>
            <FieldLabel>Name</FieldLabel>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="Engineering" />
          </div>
          <div>
            <FieldLabel>Key</FieldLabel>
            <div
              className="flex h-8 items-center rounded-[var(--radius-md)] border border-[var(--color-border)] px-2.5 font-mono text-[12.5px] text-[var(--color-muted)]"
              title={`Issues are named ${project.key}-1, ${project.key}-2, and so on. The key does not change.`}
            >
              {project.key}
            </div>
          </div>
        </div>
        <div>
          <FieldLabel>Description</FieldLabel>
          <Textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Optional"
            rows={2}
          />
        </div>
        <div>
          <FieldLabel>Color</FieldLabel>
          <ProjectColorPicker value={color} onChange={setColor} />
        </div>
        <div>
          <FieldLabel>
            <span className="inline-flex items-center gap-1.5">
              Icon
              <ProjectIcon project={{ color, icon }} size={13} />
            </span>
          </FieldLabel>
          <ProjectIconPicker value={icon} color={color} onChange={setIcon} />
        </div>

        <div className="flex items-center justify-between gap-3 rounded-[var(--radius-lg)] border border-[var(--color-border)] px-3 py-2.5">
          <div className="min-w-0">
            <div className="text-[13px] font-medium text-[var(--color-fg)]">Workflow</div>
            <p className="text-[12px] text-[var(--color-muted)]">
              The states and their handlers, the owner, the bot and the repository.
            </p>
          </div>
          <Link
            to={path(`/projects/${project.id}/workflow`)}
            onClick={onClose}
            className="inline-flex shrink-0 items-center gap-1 text-[12.5px] text-[var(--color-accent)] underline-offset-2 hover:underline focus-ring"
          >
            Open workflow
            <ArrowUpRight size={13} />
          </Link>
        </div>

        <div className="flex flex-col gap-2 border-t border-[var(--color-hairline)] pt-4">
          <FieldLabel>Danger zone</FieldLabel>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              variant="secondary"
              size="sm"
              disabled={busy}
              onClick={() => update.mutate({ id: project.id, input: { status: archived ? "active" : "archived" } })}
            >
              {archived ? <ArchiveRestore size={13} /> : <Archive size={13} />}
              {archived ? "Restore project" : "Archive project"}
            </Button>
            <Button
              type="button"
              variant="danger"
              size="sm"
              disabled={busy}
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
              <Trash2 size={13} />
              {confirmingDelete ? "Click again to delete" : "Delete project"}
            </Button>
          </div>
          {confirmingDelete && (
            <p className="text-[12px] text-[var(--color-muted)]">
              Its issues, schedules and channel are deleted too. This cannot be undone.
            </p>
          )}
        </div>

        {error && <p className="text-[12px] text-[var(--color-danger-fg)]">{error.message}</p>}
      </form>
    </Modal>
  );
}
