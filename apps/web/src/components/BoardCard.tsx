import { useEffect, useRef } from "react";
import { useSortable } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import type { Agent, Project, Task, User } from "@cotask/core";
import { Bot } from "lucide-react";
import { PriorityIcon } from "./PriorityIcon";
import { LabelChip } from "./LabelChip";
import { Avatar } from "./Avatar";
import { RoomStatus } from "./RoomStatus";
import { PullRequestChip } from "./PullRequestChip";
import { cn } from "@/lib/cn";
import { ProjectIcon } from "@/components/ProjectIcon";

interface BoardCardProps {
  task: Task;
  project?: Project;
  assignee?: User;
  assignedAgent?: Agent;
  onClick: () => void;
  /** The room of this task is open. */
  selected?: boolean;
  /** Render as a static (non-sortable) overlay clone. */
  overlay?: boolean;
}

export function BoardCard({
  task,
  project,
  assignee,
  assignedAgent,
  onClick,
  selected,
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

  const dimmed = task.status === "done" || task.status === "canceled";

  // The room panel takes space from the board. Keep the card whose room is
  // open in view.
  const el = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    if (!selected) return;
    const id = requestAnimationFrame(() =>
      el.current?.scrollIntoView({ block: "nearest", inline: "nearest", behavior: "smooth" }),
    );
    return () => cancelAnimationFrame(id);
  }, [selected]);

  return (
    <div
      ref={(node) => {
        el.current = node;
        if (!overlay) sortable.setNodeRef(node);
      }}
      style={style}
      {...(overlay ? {} : sortable.attributes)}
      {...(overlay ? {} : sortable.listeners)}
      onClick={() => {
        if (!sortable.isDragging) onClick();
      }}
      className={cn(
        "group cursor-grab rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-panel)] p-2.5 shadow-[inset_0_1px_0_0_#ffffff0a,var(--shadow-sm)] transition-[transform,border-color,box-shadow] duration-150 active:cursor-grabbing",
        !overlay &&
          "animate-fade hover:-translate-y-0.5 hover:border-[color-mix(in_srgb,var(--color-accent)_50%,transparent)] hover:shadow-[var(--shadow-md)]",
        sortable.isDragging && "opacity-40",
        selected &&
          "border-[var(--color-accent)] shadow-[0_0_0_1px_var(--color-accent),var(--shadow-sm)]",
        overlay &&
          "rotate-[1.5deg] shadow-[var(--shadow-lg)] ring-1 ring-[color-mix(in_srgb,var(--color-accent)_45%,transparent)]",
      )}
    >
      <div className="mb-1.5 flex items-center gap-2">
        <span className="font-mono text-[11px] tracking-tight text-[var(--color-faint)]">
          {task.identifier}
        </span>
        {(task.projectId || task.assigneeAgentId) && (
          <RoomStatus status={task.roomStatus} detail={task.roomDetail} />
        )}
        {task.pullRequests[0] && <PullRequestChip pr={task.pullRequests[0]} />}
        <PriorityIcon priority={task.priority} size={14} className="ml-auto" />
      </div>
      <div
        className={cn(
          "mb-2 text-[13px] leading-snug",
          dimmed
            ? "text-[var(--color-muted)] line-through decoration-[var(--color-faint)]/50"
            : "text-[var(--color-fg)]",
        )}
      >
        {task.title}
      </div>
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-1">
          {task.labels.slice(0, 2).map((l) => (
            <LabelChip key={l.id} label={l} />
          ))}
          {project && (
            <span className="inline-flex items-center gap-1 text-[10px] text-[var(--color-faint)]">
              <ProjectIcon project={project} size={11} dotClassName="h-2 w-2 rounded-[2px]" />
              {project.key}
            </span>
          )}
          {task.assigneeAgentId && (
            <span
              title={`Assigned agent: ${assignedAgent?.name ?? "Agent"}`}
              className="inline-flex items-center gap-1 rounded-full border border-[color-mix(in_srgb,var(--color-accent)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-accent)_10%,transparent)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--color-accent)]"
            >
              <Bot size={10} />
              <span className="max-w-[80px] truncate">{assignedAgent?.name ?? "Agent"}</span>
            </span>
          )}
        </div>
        {assignee && <Avatar id={assignee.id} name={assignee.name} src={assignee.avatarUrl} size={19} />}
      </div>
    </div>
  );
}
