import { ChevronRight } from "lucide-react";
import { UserAvatar } from "@/components/Avatar";
import { cn } from "@/lib/cn";

/*
 * The chat and the bot channel are conversations: what you write is a tinted
 * bubble on the right; what the agent answers is its text on the page, with
 * no box, its steps as quiet lines and how long it worked below. A time shows
 * between messages when a while has passed, not on every message.
 */

/** What you wrote: a bubble on the right. */
export function MyBubble({ text, children }: { text: string; children?: React.ReactNode }) {
  return (
    <div className="flex flex-col items-end pl-12">
      {text && (
        <div className="max-w-full rounded-[18px] bg-[color-mix(in_srgb,var(--color-accent)_14%,transparent)] px-3.5 py-2 text-[13px] leading-relaxed text-[var(--color-fg-strong)] [overflow-wrap:anywhere]">
          <span className="whitespace-pre-wrap">{text}</span>
        </div>
      )}
      {children}
    </div>
  );
}

/** What another person wrote: their avatar and name, then a bubble on the left. */
export function PersonBubble({
  name,
  userId,
  text,
  children,
}: {
  name: string;
  userId: string;
  text: string;
  children?: React.ReactNode;
}) {
  return (
    <div className="flex flex-col items-start pr-12">
      <div className="mb-1 flex items-center gap-1.5 text-[12px]">
        <UserAvatar name={name} id={userId || name} size={16} />
        <span className="font-semibold text-[var(--color-fg-strong)]">{name}</span>
      </div>
      {text && (
        <div className="max-w-full rounded-[18px] bg-[var(--color-elevated)]/70 px-3.5 py-2 text-[13px] leading-relaxed text-[var(--color-fg-strong)] [overflow-wrap:anywhere]">
          <span className="whitespace-pre-wrap">{text}</span>
        </div>
      )}
      {children}
    </div>
  );
}

/** That the agent works: a spinner and a short line. */
export function WorkingLine({ text }: { text: string }) {
  return (
    <div className="flex items-center gap-2 text-[12.5px] text-[var(--color-faint)]">
      <span className="flex w-[18px] justify-center">
        <span className="h-3 w-3 animate-spin rounded-full border-[1.5px] border-[var(--color-border)] border-t-[var(--color-accent)]" />
      </span>
      {text}
    </div>
  );
}

/** How long the agent worked on an answer; a click opens its work. */
export function WorkedFooter({
  label,
  open,
  onToggle,
}: {
  label: string;
  open?: boolean;
  onToggle?: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onToggle}
      disabled={!onToggle}
      aria-expanded={onToggle ? !!open : undefined}
      className="mt-1.5 flex items-center gap-0.5 rounded-[var(--radius-sm)] text-[12px] text-[var(--color-faint)] transition-colors hover:text-[var(--color-fg)] focus-ring disabled:pointer-events-none"
    >
      {label}
      {onToggle && <ChevronRight size={12} className={cn("transition-transform", open && "rotate-90")} />}
    </button>
  );
}

/** The time between two messages, centred: "Today 14:05", "Yesterday 09:12", "Dec 7, 19:10". */
export function ConversationTime({ time }: { time: string }) {
  return (
    <div className="py-1 text-center text-[11.5px] text-[var(--color-faint)]">
      <time dateTime={time} title={new Date(time).toLocaleString()}>
        {conversationTimeLabel(time)}
      </time>
    </div>
  );
}

export function conversationTimeLabel(iso: string, now = new Date()): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const clock = d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((day(now) - day(d)) / 86_400_000);
  if (days === 0) return `Today ${clock}`;
  if (days === 1) return `Yesterday ${clock}`;
  const date = d.toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    ...(d.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }),
  });
  return `${date}, ${clock}`;
}

/** Whether a time goes above a message: the first one, or 30 minutes or more after the one before. */
export function showsTime(time: string, previous: string | undefined): boolean {
  if (!previous) return true;
  return new Date(time).getTime() - new Date(previous).getTime() >= 30 * 60_000;
}
