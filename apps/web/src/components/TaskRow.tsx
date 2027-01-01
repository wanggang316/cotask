import type { Agent, Project, Task, User } from "@cotask/core";
import { Bot, CalendarDays } from "lucide-react";
import { StatusIcon } from "./StatusIcon";
import { PriorityIcon } from "./PriorityIcon";
import { LabelChip } from "./LabelChip";
import { Avatar } from "./Avatar";
import { RoomStatus } from "./RoomStatus";
import { PullRequestChip } from "./PullRequestChip";
import { formatDueDate, isOverdue } from "@/lib/format";
import { cn } from "@/lib/cn";
import { ProjectIcon } from "@/components/ProjectIcon";

export function TaskRow({
  task,
  project,
  assignee,
  assignedAgent,
  onClick,
  selected,
  index = 0,
}: {
  task: Task;
  project?: Project;
  assignee?: User;
  assignedAgent?: Agent;
  onClick: () => void;
  /** The room of this task is open. */
  selected?: boolean;
  index?: number;
}) {
  const overdue =
    isOverdue(task.dueDate) &&
    task.status !== "done" &&
    task.status !== "canceled";
  const due = formatDueDate(task.dueDate);
  const dimmed = task.status === "done" || task.status === "canceled";

  return (
    // Not a button element: the row holds a link to the pull request.
    <div
      role="button"
      tabIndex={0}
      onClick={onClick}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onClick();
        }
      }}
      style={{ "--i": index } as React.CSSProperties}
      className={cn(
        "group stagger-rise relative flex w-full cursor-pointer items-center gap-2.5 border-b border-[var(--color-hairline)] px-3 py-2.5 pl-4 text-left sm:gap-3 sm:px-4 sm:py-2 sm:pl-5 transition-colors hover:bg-[var(--color-elevated)]/55 focus-ring",
        selected && "bg-[var(--color-elevated)]/55",
      )}
    >
      <span
        className={cn(
          "absolute left-0 top-1/2 h-5 w-[2.5px] -translate-y-1/2 origin-center scale-y-0 rounded-r-full bg-[var(--color-accent)] transition-transform duration-150 group-hover:scale-y-100",
          selected && "scale-y-100",
        )}
      />

      <PriorityIcon priority={task.priority} size={15} />
      <StatusIcon status={task.status} size={14} />
      <span className="w-[52px] shrink-0 truncate font-mono text-[11.5px] tracking-tight text-[var(--color-faint)]">
        {task.identifier}
      </span>
      <span
        className={cn(
          "flex-1 truncate text-[13px] transition-colors",
          dimmed
            ? "text-[var(--color-muted)] line-through decoration-[var(--color-faint)]/50"
            : "text-[var(--color-fg)] group-hover:text-[var(--color-fg-strong)]",
        )}
      >
        {task.title}
      </span>

      {task.pullRequests[0] && <PullRequestChip pr={task.pullRequests[0]} />}

      {(task.projectId || task.assigneeAgentId) && (
        <RoomStatus status={task.roomStatus} detail={task.roomDetail} />
      )}

      {task.assigneeAgentId && (
        <span
          title={`Assigned agent: ${assignedAgent?.name ?? "Agent"}`}
          className="hidden shrink-0 items-center gap-1 rounded-full border border-[color-mix(in_srgb,var(--color-accent)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-accent)_10%,transparent)] px-2 py-0.5 text-[11px] font-medium text-[var(--color-accent)] sm:inline-flex"
        >
          <Bot size={11} />
          <span className="max-w-[96px] truncate">{assignedAgent?.name ?? "Agent"}</span>
        </span>
      )}

      <div className="hidden shrink-0 items-center gap-1.5 sm:flex">
        {task.labels.slice(0, 3).map((l) => (
          <LabelChip key={l.id} label={l} />
        ))}
      </div>

      {project && (
        <span className="hidden shrink-0 items-center gap-1.5 rounded-full border border-[var(--color-hairline)] bg-[var(--color-bg)]/40 px-2 py-0.5 text-[11px] text-[var(--color-muted)] sm:inline-flex">
          <ProjectIcon project={project} size={11} dotClassName="h-2 w-2 rounded-[2px]" />
          {project.key}
        </span>
      )}

      {due && (
        <span
          className={cn(
            "hidden shrink-0 items-center gap-1 text-[11px] tabular-nums sm:flex",
            overdue ? "text-[var(--color-warm)]" : "text-[var(--color-faint)]",
          )}
        >
          <CalendarDays size={12} />
          {due}
        </span>
      )}

      <span className="hidden w-5 shrink-0 justify-center sm:flex">
        {assignee ? (
          <Avatar id={assignee.id} name={assignee.name} src={assignee.avatarUrl} size={19} />
        ) : (
          <span className="h-[19px] w-[19px] rounded-full border border-dashed border-[var(--color-border)]" />
        )}
      </span>
    </div>
  );
}
