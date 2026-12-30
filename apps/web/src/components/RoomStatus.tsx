import type { RoomStatus as RoomStatusValue } from "@cotask/core";
import { Check, Clock, X } from "lucide-react";
import { cn } from "@/lib/cn";

const META: Record<RoomStatusValue, { label: string; color: string }> = {
  idle: { label: "Idle", color: "var(--color-faint)" },
  working: { label: "Working", color: "var(--color-accent)" },
  waiting: { label: "Waiting", color: "var(--color-muted)" },
  needs_input: { label: "Needs input", color: "var(--color-warm)" },
  error: { label: "Error", color: "var(--color-danger)" },
  done: { label: "Done", color: "var(--color-status-done)" },
};

/**
 * The status of a task's room: what a person must know without opening it.
 * Each status has its own glyph, so that it does not depend on color alone.
 */
export function RoomStatus({
  status,
  detail,
  className,
}: {
  status: RoomStatusValue;
  detail?: string;
  className?: string;
}) {
  const meta = META[status] ?? META.idle;
  return (
    <span
      title={detail || meta.label}
      className={cn("inline-flex shrink-0 items-center gap-1 text-[11px]", className)}
      style={{ color: meta.color }}
    >
      {status === "done" ? (
        <Check size={10} strokeWidth={3.5} />
      ) : status === "error" ? (
        <X size={10} strokeWidth={3.5} />
      ) : status === "waiting" ? (
        <Clock size={10} strokeWidth={2.5} />
      ) : status === "idle" ? (
        <span className="h-1.5 w-1.5 rounded-full border-[1.5px] border-current" />
      ) : (
        <span
          className={cn(
            "h-1.5 w-1.5 rounded-full bg-current",
            status === "working" && "animate-pulse",
          )}
        />
      )}
      {meta.label}
    </span>
  );
}
