import { useEffect, useRef, useState } from "react";
import {
  ArrowRight,
  CircleAlert,
  CircleHelp,
  Clock,
  CornerDownRight,
  MessageSquare,
  Plus,
  Reply,
  TriangleAlert,
  X,
  Zap,
} from "lucide-react";
import type {
  ChannelEvent,
  ChannelPart,
  ChooseChannelRouteInput,
  OwnerWorkStatus,
  ProjectBot,
} from "@cotask/core";
import { cn } from "@/lib/cn";

export interface ChannelReplyTarget {
  event: ChannelEvent;
  part: ChannelPart | null;
}

export interface ChannelRouteMutation {
  isPending: boolean;
  error: Error | null;
  variables?: ChooseChannelRouteInput;
  mutate: (input: ChooseChannelRouteInput) => void;
}

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

/** Builds the server ownerWork map key for a source message and part number. */
export function ownerWorkKey(sourceSeq: number, part = 1): string {
  return part > 1 ? `${sourceSeq}:${part}` : String(sourceSeq);
}

/** Resolves the live ownerWork status for a source message part. */
export function resolveOwnerWork(
  bot: ProjectBot | undefined,
  sourceSeq: number,
  part = 1,
  inlineWork?: OwnerWorkStatus | null,
): OwnerWorkStatus | null {
  if (inlineWork) return inlineWork;
  if (!sourceSeq || !bot?.ownerWork) return null;
  return bot.ownerWork[ownerWorkKey(sourceSeq, part)] ?? null;
}

/** Returns safe non-empty quote text for a channel message or split part. */
export function replyPreviewText(ev: ChannelEvent, part?: ChannelPart | null): string {
  const partText = part?.sourceText?.trim();
  if (partText) return partText;
  const text = str(ev.payload.text).trim();
  if (text) return text;
  const files = Array.isArray(ev.payload.files) ? ev.payload.files : [];
  for (const item of files) {
    if (item && typeof item === "object") {
      const name = str((item as Record<string, unknown>).name).trim();
      if (name) return name;
    }
  }
  return "Attachment";
}

/**
 * Resolves the part number to send in replyTo.
 * Unsplit user root messages pin part 1; nested replies and owner questions
 * omit part so the server inherits their bound part.
 */
export function resolveReplyPart(ev: ChannelEvent, part?: ChannelPart | null): number | undefined {
  if (part) return part.part;
  if (ev.parts.length === 0 && str(ev.payload.by) === "user" && ev.payload.replyTo == null) {
    return 1;
  }
  return undefined;
}

function partStatusLabel(handling: string): string {
  switch (handling) {
    case "pending":
      return "Needs a destination";
    case "failed":
      return "Owner unavailable";
    case "handed_off":
      return "Draft with owner";
    case "forwarded":
      return "Sent to issue";
    case "backlog":
      return "Backlog";
    case "started":
      return "Started";
    case "canceled":
      return "Canceled";
    default:
      return handling;
  }
}

function ownerWorkMeta(status: OwnerWorkStatus): {
  label: string;
  icon: React.ReactNode;
  toneClass: string;
} {
  switch (status) {
    case "queued":
      return {
        label: "Owner queued",
        icon: <Clock size={12} />,
        toneClass: "border-[var(--color-border)] bg-[var(--color-panel)] text-[var(--color-muted)]",
      };
    case "active":
      return {
        label: "Owner active",
        icon: <Zap size={12} />,
        toneClass:
          "border-[color-mix(in_srgb,var(--color-accent)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-accent)_10%,transparent)] text-[var(--color-accent)]",
      };
    case "waiting":
      return {
        label: "Waiting for input",
        icon: <MessageSquare size={12} />,
        toneClass:
          "border-[color-mix(in_srgb,var(--color-warm)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-warm)_10%,transparent)] text-[var(--color-warm)]",
      };
    case "failed":
      return {
        label: "Owner failed",
        icon: <TriangleAlert size={12} />,
        toneClass:
          "border-[color-mix(in_srgb,var(--color-danger)_35%,transparent)] bg-[color-mix(in_srgb,var(--color-danger)_10%,transparent)] text-[var(--color-danger-fg,var(--color-danger))]",
      };
  }
}

export function OwnerWorkBadge({
  status,
  taskId,
  identifier,
  onOpenRoom,
}: {
  status: OwnerWorkStatus;
  taskId?: string | null;
  identifier?: string;
  onOpenRoom?: (taskId: string) => void;
}) {
  const meta = ownerWorkMeta(status);
  const baseClass = cn(
    "inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11.5px] font-medium",
    meta.toneClass,
  );
  if (taskId && onOpenRoom) {
    return (
      <button
        type="button"
        onClick={() => onOpenRoom(taskId)}
        title={identifier ? `Open ${identifier}` : "Open issue room"}
        className={cn(baseClass, "transition-opacity hover:opacity-85 focus-ring")}
      >
        {meta.icon}
        <span>{meta.label}</span>
      </button>
    );
  }
  return (
    <span className={baseClass}>
      {meta.icon}
      <span>{meta.label}</span>
    </span>
  );
}

export function ReplyQuote({ text, align = "start" }: { text: string; align?: "start" | "end" }) {
  const trimmed = text.trim();
  if (!trimmed) return null;
  return (
    <blockquote
      className={cn(
        "max-w-full border-l-2 border-[var(--color-border)] pl-2.5 text-[12px] leading-snug text-[var(--color-muted)]",
        align === "end" ? "ml-12 text-left" : "mr-12 text-left",
      )}
    >
      <p className="line-clamp-2 [overflow-wrap:anywhere]">{trimmed}</p>
    </blockquote>
  );
}

export function ReplyControl({
  event,
  onReply,
}: {
  event: ChannelEvent;
  onReply: (target: ChannelReplyTarget) => void;
}) {
  const [menuOpen, setMenuOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!menuOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      if (!containerRef.current?.contains(e.target as Node)) setMenuOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setMenuOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [menuOpen]);

  if (event.parts.length > 1) {
    return (
      <div ref={containerRef} className="relative inline-block">
        <button
          type="button"
          aria-haspopup="menu"
          aria-expanded={menuOpen}
          onClick={() => setMenuOpen((v) => !v)}
          className="inline-flex items-center gap-1 rounded-[var(--radius-sm)] px-1.5 py-0.5 text-[11.5px] font-medium text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
        >
          <Reply size={12} />
          Reply
        </button>
        {menuOpen && (
          <div
            role="menu"
            aria-label="Reply to part"
            className="absolute right-0 z-20 mt-1 min-w-[220px] max-w-[320px] rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] p-1 shadow-[var(--shadow-md,0_8px_24px_rgba(0,0,0,0.2))]"
          >
            {event.parts.map((part) => {
              const key = part.identifier || `Part ${part.part}`;
              const label = `${key} · ${replyPreviewText(event, part)}`;
              return (
                <button
                  key={part.part}
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    onReply({ event, part });
                  }}
                  className="flex w-full items-center gap-2 rounded-[var(--radius-sm)] px-2.5 py-1.5 text-left text-[12px] text-[var(--color-fg)] hover:bg-[var(--color-elevated)] focus-ring"
                >
                  <span className="truncate">{label}</span>
                </button>
              );
            })}
          </div>
        )}
      </div>
    );
  }

  return (
    <button
      type="button"
      onClick={() => onReply({ event, part: event.parts[0] ?? null })}
      className="inline-flex items-center gap-1 rounded-[var(--radius-sm)] px-1.5 py-0.5 text-[11.5px] font-medium text-[var(--color-muted)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
    >
      <Reply size={12} />
      Reply
    </button>
  );
}

export function ReplyPreviewBanner({
  target,
  onCancel,
}: {
  target: ChannelReplyTarget;
  onCancel: () => void;
}) {
  const preview = replyPreviewText(target.event, target.part);
  const identifier = target.part?.identifier || str(target.event.payload.identifier);
  const heading = identifier
    ? `Replying to ${identifier}`
    : target.part && target.event.parts.length > 1
      ? `Replying to Part ${target.part.part}`
      : target.event.author
        ? `Replying to ${target.event.author}`
        : "Replying";

  return (
    <div
      role="region"
      aria-label="Reply preview"
      className="mb-2 flex items-start gap-2 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/60 px-3 py-2"
    >
      <Reply size={13} className="mt-0.5 shrink-0 text-[var(--color-muted)]" />
      <div className="min-w-0 flex-1 border-l-2 border-[var(--color-accent)] pl-2">
        <p className="text-[11px] font-medium text-[var(--color-muted)]">{heading}</p>
        <p className="line-clamp-2 text-[12px] text-[var(--color-fg)] [overflow-wrap:anywhere]">{preview}</p>
      </div>
      <button
        type="button"
        onClick={onCancel}
        aria-label="Cancel reply"
        title="Cancel reply"
        className="flex h-6 w-6 shrink-0 items-center justify-center rounded-[var(--radius-sm)] text-[var(--color-faint)] transition-colors hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
      >
        <X size={13} />
      </button>
    </div>
  );
}

export function ChannelPartList({
  event,
  isMine,
  bot,
  taskIdByIdentifier,
  onOpenRoom,
  chooseRoute,
  canReply,
  onReply,
}: {
  event: ChannelEvent;
  isMine: boolean;
  bot: ProjectBot | undefined;
  taskIdByIdentifier: ReadonlyMap<string, string>;
  onOpenRoom: (taskId: string) => void;
  chooseRoute: ChannelRouteMutation;
  canReply: boolean;
  onReply: (target: ChannelReplyTarget) => void;
}) {
  if (event.parts.length === 0) return null;
  const eventText = str(event.payload.text);

  return (
    <div className={cn("mt-2 flex flex-col gap-2", isMine ? "items-end pl-12" : "items-start pr-12")}>
      {event.parts.map((part) => {
        const pending = part.handling === "pending";
        const failed = part.handling === "failed";
        const showExcerpt = event.parts.length > 1 || (part.sourceText !== "" && part.sourceText !== eventText);
        const taskId = part.taskId || (part.identifier ? taskIdByIdentifier.get(part.identifier) : undefined);
        const work = resolveOwnerWork(bot, event.seq, part.part, part.ownerWork);
        const partError =
          pending &&
          chooseRoute.error &&
          chooseRoute.variables?.sourceSeq === event.seq &&
          (chooseRoute.variables?.part ?? 1) === part.part
            ? chooseRoute.error.message
            : null;

        return (
          <div
            key={part.part}
            className={cn(
              "flex w-full max-w-[520px] flex-col gap-1.5 rounded-[var(--radius-md)] border border-[var(--color-hairline)] bg-[var(--color-panel)]/60 px-3 py-2 text-[12.5px]",
              isMine ? "items-end text-right" : "items-start text-left",
            )}
          >
            {showExcerpt && (
              <div className="flex w-full items-start justify-between gap-2 text-left">
                <p className="min-w-0 flex-1 text-[var(--color-fg-strong)] [overflow-wrap:anywhere]">
                  {part.part}. {part.sourceText}
                </p>
                {canReply && event.parts.length > 1 && (
                  <button
                    type="button"
                    onClick={() => onReply({ event, part })}
                    aria-label={`Reply to part ${part.part}`}
                    className="inline-flex shrink-0 items-center gap-1 rounded-[var(--radius-sm)] px-1.5 py-0.5 text-[11px] font-medium text-[var(--color-muted)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-fg)] focus-ring"
                  >
                    <Reply size={11} />
                    Reply
                  </button>
                )}
              </div>
            )}

            <div
              className={cn(
                "flex flex-wrap items-center gap-1.5 text-[12px]",
                pending || failed ? "text-[var(--color-warm)]" : "text-[var(--color-muted)]",
              )}
            >
              {failed ? (
                <CircleAlert size={13} />
              ) : pending ? (
                <CircleHelp size={13} />
              ) : (
                <>
                  <CornerDownRight size={13} />
                  {taskId && part.identifier ? (
                    <button
                      type="button"
                      onClick={() => onOpenRoom(taskId)}
                      className="font-mono font-semibold text-[var(--color-accent)] hover:underline focus-ring"
                    >
                      {part.identifier}
                    </button>
                  ) : (
                    <span className="font-mono font-semibold text-[var(--color-fg-strong)]">
                      {part.identifier || "Issue unavailable"}
                    </span>
                  )}
                </>
              )}
              <span>{partStatusLabel(part.handling)}</span>
            </div>

            {work && (
              <OwnerWorkBadge
                status={work}
                taskId={taskId}
                identifier={part.identifier}
                onOpenRoom={onOpenRoom}
              />
            )}

            {failed && (
              <p className="text-[11.5px] text-[var(--color-muted)]">
                Ask the bot to retry message #{event.seq}, part {part.part} when the owner is available.
              </p>
            )}

            {pending && isMine && (
              <div
                role="group"
                aria-label={`Choose destination for part ${part.part}`}
                className="mt-1 flex w-full flex-col gap-1.5 text-left"
              >
                {part.candidates.map((candidate) => (
                  <button
                    key={candidate.id}
                    type="button"
                    disabled={chooseRoute.isPending}
                    onClick={() =>
                      chooseRoute.mutate({
                        sourceSeq: event.seq,
                        part: part.part,
                        target: candidate.id,
                      })
                    }
                    className="flex w-full items-center gap-2 rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-left text-[12.5px] font-medium text-[var(--color-fg-strong)] transition-colors hover:border-[var(--color-accent)] hover:bg-[var(--color-elevated)] focus-ring disabled:pointer-events-none disabled:opacity-50"
                  >
                    <ArrowRight size={13} className="shrink-0 text-[var(--color-muted)]" />
                    <span className="font-mono text-[12px] text-[var(--color-accent)]">
                      {candidate.identifier}
                    </span>
                    <span className="text-[var(--color-faint)]">·</span>
                    <span className="min-w-0 flex-1 truncate">{candidate.title}</span>
                  </button>
                ))}
                <button
                  type="button"
                  disabled={chooseRoute.isPending}
                  onClick={() =>
                    chooseRoute.mutate({
                      sourceSeq: event.seq,
                      part: part.part,
                      target: "new",
                    })
                  }
                  className="flex w-full items-center gap-2 rounded-[var(--radius-md)] border border-dashed border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-left text-[12.5px] font-medium text-[var(--color-fg)] transition-colors hover:border-[var(--color-accent)] hover:bg-[var(--color-elevated)] focus-ring disabled:pointer-events-none disabled:opacity-50"
                >
                  <Plus size={13} className="shrink-0 text-[var(--color-muted)]" />
                  <span>New issue</span>
                </button>
              </div>
            )}

            {partError && (
              <p role="alert" className="text-[11.5px] text-[var(--color-danger-fg)]">
                {partError}
              </p>
            )}
          </div>
        );
      })}
    </div>
  );
}
