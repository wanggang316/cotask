import { useSortable } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import type { Project, Task, User } from "@cotask/core";
import { PriorityIcon } from "./PriorityIcon";
import { LabelChip } from "./LabelChip";
import { Avatar } from "./Avatar";
import { cn } from "@/lib/cn";

interface BoardCardProps {
  task: Task;
  project?: Project;
  assignee?: User;
  onClick: () => void;
  /** Render as a static (non-sortable) overlay clone. */
  overlay?: boolean;
}

export function BoardCard({
  task,
  project,
  assignee,
  onClick,
  overlay,
}: BoardCardProps) {
  const sortable = useSortable({
    id: task.id,
    data: { type: "task", task },
    disabled: overlay,
  });

  const style = overlay
    ? undefined
    : {
        transform: CSS.Translate.toString(sortable.transform),
        transition: sortable.transition,
      };

  return (
    <div
      ref={overlay ? undefined : sortable.setNodeRef}
      style={style}
      {...(overlay ? {} : sortable.attributes)}
      {...(overlay ? {} : sortable.listeners)}
      onClick={() => {
        if (!sortable.isDragging) onClick();
      }}
      className={cn(
        "cursor-grab rounded-md border border-[var(--color-border)] bg-[var(--color-panel)] p-2.5 transition-colors hover:border-[var(--color-accent)]/60 active:cursor-grabbing",
        sortable.isDragging && "opacity-40",
        overlay && "rotate-1 shadow-2xl ring-1 ring-[var(--color-accent)]/40",
      )}
    >
      <div className="mb-1.5 flex items-center justify-between">
        <span className="font-mono text-[11px] text-[var(--color-faint)]">
          {task.identifier}
        </span>
        <PriorityIcon priority={task.priority} size={14} />
      </div>
      <div className="mb-2 text-[13px] leading-snug text-[var(--color-fg)]">
        {task.title}
      </div>
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1">
          {task.labels.slice(0, 2).map((l) => (
            <LabelChip key={l.id} label={l} />
          ))}
          {project && (
            <span className="inline-flex items-center gap-1 text-[10px] text-[var(--color-faint)]">
              <span
                className="h-2 w-2 rounded-full"
                style={{ backgroundColor: project.color || "#8a8f98" }}
              />
              {project.key}
            </span>
          )}
        </div>
        {assignee && <Avatar id={assignee.id} name={assignee.name} size={18} />}
      </div>
    </div>
  );
}
