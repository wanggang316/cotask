import type { Project, Task, User } from "@cotask/core";
import { CalendarDays } from "lucide-react";
import { StatusIcon } from "./StatusIcon";
import { PriorityIcon } from "./PriorityIcon";
import { LabelChip } from "./LabelChip";
import { Avatar } from "./Avatar";
import { formatDueDate, isOverdue } from "@/lib/format";
import { cn } from "@/lib/cn";

export function TaskRow({
  task,
  project,
  assignee,
  onClick,
}: {
  task: Task;
  project?: Project;
  assignee?: User;
  onClick: () => void;
}) {
  const overdue = isOverdue(task.dueDate) && task.status !== "done" && task.status !== "canceled";
  const due = formatDueDate(task.dueDate);

  return (
    <button
      onClick={onClick}
      className="group flex w-full items-center gap-2.5 border-b border-[var(--color-hairline)] px-4 py-2 text-left transition-colors hover:bg-[var(--color-elevated)] focus-ring"
    >
      <PriorityIcon priority={task.priority} size={15} />
      <StatusIcon status={task.status} size={14} />
      <span className="w-[64px] shrink-0 truncate font-mono text-[12px] text-[var(--color-faint)]">
        {task.identifier}
      </span>
      <span
        className={cn(
          "flex-1 truncate text-[13px] text-[var(--color-fg)]",
          (task.status === "done" || task.status === "canceled") &&
            "text-[var(--color-muted)]",
        )}
      >
        {task.title}
      </span>

      <div className="flex shrink-0 items-center gap-1.5">
        {task.labels.slice(0, 3).map((l) => (
          <LabelChip key={l.id} label={l} />
        ))}
      </div>

      {project && (
        <span className="hidden shrink-0 items-center gap-1.5 rounded px-1.5 py-0.5 text-[11px] text-[var(--color-muted)] sm:inline-flex">
          <span
            className="h-2 w-2 rounded-full"
            style={{ backgroundColor: project.color || "#8a8f98" }}
          />
          {project.key}
        </span>
      )}

      {due && (
        <span
          className={cn(
            "flex shrink-0 items-center gap-1 text-[11px]",
            overdue ? "text-[#e08a6e]" : "text-[var(--color-faint)]",
          )}
        >
          <CalendarDays size={12} />
          {due}
        </span>
      )}

      <span className="flex w-5 shrink-0 justify-center">
        {assignee ? (
          <Avatar id={assignee.id} name={assignee.name} size={18} />
        ) : (
          <span className="h-[18px] w-[18px] rounded-full border border-dashed border-[var(--color-border)]" />
        )}
      </span>
    </button>
  );
}
