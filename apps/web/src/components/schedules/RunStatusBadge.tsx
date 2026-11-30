import type { ScheduleRunStatus } from "@cotask/core";
import { cn } from "@/lib/cn";

const STYLES: Record<ScheduleRunStatus, { label: string; color: string }> = {
  pending: { label: "Starting", color: "var(--color-faint)" },
  running: { label: "Running", color: "var(--color-status-in)" },
  completed: { label: "Completed", color: "var(--color-status-done)" },
  canceled: { label: "Canceled", color: "var(--color-status-canceled)" },
  skipped: { label: "Skipped", color: "var(--color-prio-medium)" },
  failed: { label: "Failed", color: "var(--color-danger)" },
};

/** The status of a run of a schedule. */
export function RunStatusBadge({ status, className }: { status: ScheduleRunStatus; className?: string }) {
  const s = STYLES[status];
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded-full border border-[var(--color-border)] px-1.5 py-px text-[11px] font-medium text-[var(--color-muted)]",
        className,
      )}
    >
      <span className="h-1.5 w-1.5 rounded-full" style={{ backgroundColor: s.color }} />
      {s.label}
    </span>
  );
}
