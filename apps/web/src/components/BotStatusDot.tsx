import type { BotStatus } from "@cotask/core";
import { cn } from "@/lib/cn";

const META: Record<BotStatus, { label: string; color: string }> = {
  idle: { label: "Idle", color: "var(--color-faint)" },
  working: { label: "Working", color: "var(--color-accent)" },
  needs_input: { label: "Waiting for a person", color: "var(--color-warm)" },
  error: { label: "Error", color: "var(--color-danger)" },
};

/** The label of a status of a bot, for a title or a screen reader. */
export function botStatusLabel(status: BotStatus): string {
  return `Bot: ${(META[status] ?? META.idle).label}`;
}

/**
 * A dot with the status of the bot of a project. It sits on the corner of
 * the tile of the project; a ring in the color of the surface separates it
 * from the tile. Working pulses. The dot is hidden from screen readers: the
 * caller puts botStatusLabel after the name of the project, so that the
 * name stays first.
 */
export function BotStatusDot({ status, className }: { status: BotStatus; className?: string }) {
  const meta = META[status] ?? META.idle;
  return (
    <span
      aria-hidden
      title={botStatusLabel(status)}
      data-bot-status={status}
      className={cn("relative flex h-2.5 w-2.5 rounded-full bg-[var(--color-surface)] p-[1.5px]", className)}
    >
      {status === "working" && (
        <span
          className="absolute inset-[1.5px] animate-ping rounded-full opacity-60 motion-reduce:hidden"
          style={{ background: meta.color }}
        />
      )}
      <span className="relative h-full w-full rounded-full" style={{ background: meta.color }} />
    </span>
  );
}
